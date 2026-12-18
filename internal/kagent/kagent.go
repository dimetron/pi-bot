// Package kagent is the client for the kagent controller API (gRPC-Web).
//
// Method names and request shapes follow kagent v1.0.0-alpha17
// (proto/kagent/api/v1, proto/a2a.proto), the build running on the k3s box.
package kagent

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	neturl "net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	apiv1 "github.com/kagent-dev/kagent/go/api/gen/kagent/api/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/grpcweb"
	"github.com/dimetron/pi-bot/internal/mascot"
)

// DefaultURL is a kagent API on this machine (e.g. a local kind cluster behind
// a gateway on port 8080); gRPC-Web is called under /api. Any other server is a
// profile in Settings, or -url / PIBOT_KAGENT_URL.
const DefaultURL = "http://kagent-api.localhost:8080"

const (
	agentSvc     = "kagent.api.v1.AgentService/"
	templateSvc  = "kagent.api.v1.AgentTemplateService/"
	sessionSvc   = "kagent.api.v1.SessionService/"
	scheduleSvc  = "kagent.api.v1.ScheduledRunService/"
	systemSvc    = "kagent.api.v1.SystemService/"
	harnessSvc   = "kagent.api.v1.HarnessService/"
	modelSvc     = "kagent.api.v1.ModelService/"
	a2aSvc       = "lf.a2a.v1.A2AService/"
	pageLimit    = 100
	maxPageCount = 1000
)

// Client talks to one kagent controller. Its endpoint can change while it is
// in use (Settings in the app); calls in flight finish on the old one.
type Client struct {
	conn    atomic.Pointer[grpcweb.Client]
	token   string
	trusted []string // with NewScoped: the only origins that get the token
}

// New returns a client for baseURL (the kagent UI origin). token is optional.
func New(baseURL, token string) *Client {
	c := &Client{token: token}
	c.SetURL(baseURL)
	return c
}

// NewScoped is New, but the token is sent only while the client points at the
// host of one of the trusted URLs. The app takes endpoints typed into
// Settings, and a mistyped or pasted host must not receive the bearer token.
func NewScoped(baseURL, token string, trusted ...string) *Client {
	c := &Client{token: token, trusted: trusted}
	if len(trusted) == 0 {
		c.trusted = []string{baseURL}
	}
	c.SetURL(baseURL)
	return c
}

// SetURL points the client at another kagent UI origin.
func (c *Client) SetURL(baseURL string) { c.SetEndpoint(baseURL, nil) }

// SetEndpoint points the client at another kagent UI origin, reached through
// rt (a proxy, spec 113); nil rt is http.DefaultTransport.
func (c *Client) SetEndpoint(baseURL string, rt http.RoundTripper) {
	c.conn.Store(&grpcweb.Client{
		BaseURL: strings.TrimRight(baseURL, "/") + "/api",
		HTTP:    &http.Client{Timeout: 0, Transport: rt},
		Token:   c.tokenFor(baseURL),
	})
}

func (c *Client) tokenFor(baseURL string) string {
	if c.trusted == nil {
		return c.token
	}
	host := func(raw string) string {
		u, err := neturl.Parse(raw)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Host)
	}
	h := host(baseURL)
	for _, t := range c.trusted {
		if h != "" && h == host(t) {
			return c.token
		}
	}
	return ""
}

func (c *Client) rpc() *grpcweb.Client { return c.conn.Load() }

// Ref names an agent.
type Ref struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func (r Ref) Tenant() string { return r.Namespace + "/" + r.Name }

func (r Ref) pb() *apiv1.ResourceReference {
	return &apiv1.ResourceReference{Namespace: r.Namespace, Name: r.Name}
}

func refOf(p *apiv1.ResourceReference) Ref {
	return Ref{Namespace: p.GetNamespace(), Name: p.GetName()}
}

// Agent is the subset of an Agent CR the app shows.
type Agent struct {
	Ref         Ref               `json:"ref"`
	DisplayName string            `json:"displayName"`
	Description string            `json:"description"`
	Ready       bool              `json:"ready"`
	Reason      string            `json:"reason,omitempty"`
	Harness     string            `json:"harness"`
	Template    string            `json:"template,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Pinned      bool              `json:"pinned"`
	Group       string            `json:"group"`   // pi-bot/group label, else the namespace
	Managed     bool              `json:"managed"` // created by pi-bot, so the app may relabel it
	Subagents   []string          `json:"subagents,omitempty"`
	// From the template and status, for the agent panel.
	ModelConfig   string   `json:"modelConfig,omitempty"`
	ModelConfigNS string   `json:"-"`               // the reference's namespace, if not the agent's
	Model         string   `json:"model,omitempty"` // spec.model of that ModelConfig
	Tools         []string `json:"tools,omitempty"` // MCP server names
	Instructions  string   `json:"instructions,omitempty"`
	Revision      string   `json:"revision,omitempty"` // latest prepared revision
	// Icon names the harness product (claude-code, codex, pi, ...) whose mark
	// the UI shows as the avatar; "" keeps the letter avatar.
	Icon string `json:"icon,omitempty"`
	// Avatar is the stored pi-bot/avatar choice ("<shape>/<colour>", or "").
	// Mascot is what to draw for agents on the managed ADK runtime: Avatar if
	// valid, else the agent's default (internal/mascot). "" for other icons.
	Avatar string `json:"avatar,omitempty"`
	Mascot string `json:"mascot,omitempty"`
}

// Session is one conversation with an agent.
type Session struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	State     string    `json:"state"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// User returns the identity the controller assigns this client.
func (c *Client) User(ctx context.Context) (string, error) {
	var out apiv1.GetCurrentUserResponse
	if err := c.rpc().Unary(ctx, systemSvc+"GetCurrentUser", &apiv1.GetCurrentUserRequest{}, &out); err != nil {
		return "", err
	}
	return out.GetClaims().GetFields()["sub"].GetStringValue(), nil
}

// Agents lists agents in all namespaces, resolving templates referenced by name.
func (c *Client) Agents(ctx context.Context) ([]Agent, error) {
	var raw []*apiv1.Agent
	err := paginate(func(token string) (string, error) {
		var out apiv1.ListAgentsResponse
		err := c.rpc().Unary(ctx, agentSvc+"ListAgents", &apiv1.ListAgentsRequest{Page: &apiv1.PageRequest{Limit: pageLimit, PageToken: token}}, &out)
		raw = append(raw, out.GetAgents()...)
		return out.GetPage().GetNextPageToken(), err
	})
	if err != nil {
		return nil, err
	}
	templates, err := c.templateSpecs(ctx)
	if err != nil {
		return nil, err
	}
	// Icons are cosmetic: without them the list still works.
	icons, err := c.harnessIcons(ctx)
	if err != nil {
		icons = nil
	}
	models, err := c.modelNames(ctx)
	if err != nil {
		models = nil
	}
	agents := make([]Agent, 0, len(raw))
	for _, a := range raw {
		ag := parseAgent(a, templates)
		ag.Icon = icons[Ref{Namespace: ag.Ref.Namespace, Name: ag.Harness}]
		ag.Model = models[Ref{Namespace: ag.ModelConfigNamespace(), Name: ag.ModelConfig}]
		if ag.Icon == "adk" {
			ag.Mascot = mascot.Resolve(ag.Avatar, ag.Ref.Namespace, ag.Ref.Name)
		}
		agents = append(agents, ag)
	}
	sort.Slice(agents, func(i, j int) bool {
		if agents[i].Pinned != agents[j].Pinned {
			return agents[i].Pinned
		}
		return strings.ToLower(agents[i].DisplayName) < strings.ToLower(agents[j].DisplayName)
	})
	return agents, nil
}

func (c *Client) templateSpecs(ctx context.Context) (map[Ref]map[string]any, error) {
	specs := map[Ref]map[string]any{}
	err := paginate(func(token string) (string, error) {
		var out apiv1.ListAgentTemplatesResponse
		err := c.rpc().Unary(ctx, templateSvc+"ListAgentTemplates", &apiv1.ListAgentTemplatesRequest{Page: &apiv1.PageRequest{Limit: pageLimit, PageToken: token}}, &out)
		for _, t := range out.GetAgentTemplates() {
			obj := t.GetResource().GetValue().AsMap()
			spec, _ := obj["spec"].(map[string]any)
			specs[refOf(t.GetRef())] = spec
		}
		return out.GetPage().GetNextPageToken(), err
	})
	return specs, err
}

// Sessions lists an agent's sessions, newest first.
func (c *Client) Sessions(ctx context.Context, agent Ref) ([]Session, error) {
	var sessions []Session
	err := paginate(func(token string) (string, error) {
		var out apiv1.ListSessionsResponse
		err := c.rpc().Unary(ctx, sessionSvc+"ListSessions", &apiv1.ListSessionsRequest{Agent: agent.pb(), Page: &apiv1.PageRequest{Limit: pageLimit, PageToken: token}}, &out)
		for _, s := range out.GetSessions() {
			sessions = append(sessions, Session{
				ID: s.GetId(), Name: s.GetName(), UpdatedAt: s.GetUpdatedAt().AsTime(),
				State: strings.TrimPrefix(s.GetState().String(), "RUNTIME_STATE_"),
			})
		}
		return out.GetPage().GetNextPageToken(), err
	})
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt) })
	return sessions, err
}

// DeleteSession removes a conversation.
func (c *Client) DeleteSession(ctx context.Context, id string) error {
	return c.rpc().Unary(ctx, sessionSvc+"DeleteSession", &apiv1.DeleteSessionRequest{SessionId: id}, &apiv1.DeleteSessionResponse{})
}

// History loads a session's transcript.
func (c *Client) History(ctx context.Context, agent Ref, sessionID string) ([]chat.Message, error) {
	t, err := c.Transcript(ctx, agent, sessionID)
	return t.Messages, err
}

// Transcript is a session's messages plus the task still running in it, if
// any, so a client can attach to it (spec 115).
type Transcript struct {
	Messages []chat.Message
	Running  string // id of the newest submitted or working task
}

// Transcript loads a session's messages and finds a running task.
func (c *Client) Transcript(ctx context.Context, agent Ref, sessionID string) (Transcript, error) {
	var tasks []*a2apb.Task
	size, artifacts := int32(pageLimit), true
	err := paginate(func(token string) (string, error) {
		var out a2apb.ListTasksResponse
		err := c.rpc().Unary(hitl(ctx), a2aSvc+"ListTasks", &a2apb.ListTasksRequest{
			Tenant: agent.Tenant(), ContextId: sessionID, PageSize: &size, PageToken: token, IncludeArtifacts: &artifacts,
		}, &out)
		tasks = append(tasks, out.GetTasks()...)
		return out.GetNextPageToken(), err
	})
	if err != nil {
		return Transcript{}, err
	}
	return Transcript{Messages: chat.History(tasks), Running: running(tasks)}, nil
}

// running is the newest task that is still submitted or working.
func running(tasks []*a2apb.Task) string {
	var id string
	var at time.Time
	for _, t := range tasks {
		switch t.GetStatus().GetState() {
		case a2apb.TaskState_TASK_STATE_SUBMITTED, a2apb.TaskState_TASK_STATE_WORKING:
			if ts := t.GetStatus().GetTimestamp().AsTime(); id == "" || ts.After(at) {
				id, at = t.GetId(), ts
			}
		}
	}
	return id
}

// CreateSession starts a conversation. requestID makes retries idempotent.
func (c *Client) CreateSession(ctx context.Context, agent Ref, requestID, name string) (string, error) {
	var out apiv1.CreateSessionResponse
	if err := c.rpc().Unary(ctx, sessionSvc+"CreateSession", &apiv1.CreateSessionRequest{Agent: agent.pb(), RequestId: requestID, Name: name}, &out); err != nil {
		return "", err
	}
	s := out.GetSession()
	if s.GetId() == "" {
		return "", errors.New("kagent: session creation returned no id")
	}
	if s.GetState() == apiv1.RuntimeState_RUNTIME_STATE_FAILED {
		return "", fmt.Errorf("kagent: session failed: %s", s.GetFailure().GetMessage())
	}
	return s.GetId(), nil
}

// Send streams a reply to text in sessionID. The caller creates the session.
func (c *Client) Send(ctx context.Context, agent Ref, sessionID, messageID, text string) iter.Seq2[chat.Event, error] {
	return c.stream(ctx, agent, &a2apb.Message{
		MessageId: messageID, ContextId: sessionID, Role: a2apb.Role_ROLE_USER,
		Parts: []*a2apb.Part{{Content: &a2apb.Part_Text{Text: text}}},
	})
}

// Respond answers a paused task (spec 109) and streams the resumed turn. The
// HITL payload must be declared in Extensions too, or kagent's harness reads
// the message as plain text.
func (c *Client) Respond(ctx context.Context, agent Ref, sessionID, taskID, messageID string, r chat.Response) iter.Seq2[chat.Event, error] {
	payload, err := r.Payload()
	if err == nil {
		err = r.Validate()
	}
	if err == nil && taskID == "" {
		err = errors.New("kagent: the paused task has no id")
	}
	if err != nil {
		return func(yield func(chat.Event, error) bool) { yield(chat.Event{}, err) }
	}
	return c.stream(ctx, agent, &a2apb.Message{
		MessageId: messageID, ContextId: sessionID, TaskId: taskID, Role: a2apb.Role_ROLE_USER,
		Extensions: []string{chat.HITLExtensionURI},
		Metadata:   &structpb.Struct{Fields: map[string]*structpb.Value{chat.HITLExtensionURI: structpb.NewStructValue(payload)}},
		Parts:      []*a2apb.Part{{Content: &a2apb.Part_Text{Text: r.Text()}}},
	})
}

// hitl requests kagent's HITL extension. Without it a pause has no id and
// can't be answered, so every A2A call sends it; reads ignore it.
func hitl(ctx context.Context) context.Context {
	ctx = grpcweb.WithHeader(ctx, "A2A-Version", "1.0")
	return grpcweb.WithHeader(ctx, "A2A-Extensions", chat.HITLExtensionURI)
}

func (c *Client) stream(ctx context.Context, agent Ref, msg *a2apb.Message) iter.Seq2[chat.Event, error] {
	return c.events(ctx, "SendStreamingMessage", &a2apb.SendMessageRequest{Tenant: agent.Tenant(), Message: msg})
}

// Subscribe re-attaches to a task that is still running, e.g. after the
// stream dropped or the app restarted (spec 115). A finished task comes back
// once as its final snapshot.
func (c *Client) Subscribe(ctx context.Context, agent Ref, taskID string) iter.Seq2[chat.Event, error] {
	return c.events(ctx, "SubscribeToTask", &a2apb.SubscribeToTaskRequest{Tenant: agent.Tenant(), Id: taskID})
}

func (c *Client) events(ctx context.Context, method string, req proto.Message) iter.Seq2[chat.Event, error] {
	return func(yield func(chat.Event, error) bool) {
		terminal := false
		for resp, err := range grpcweb.Stream(hitl(ctx), c.rpc(), a2aSvc+method, req, func() *a2apb.StreamResponse { return &a2apb.StreamResponse{} }) {
			if err != nil {
				yield(chat.Event{}, err)
				return
			}
			for _, ev := range chat.Map(resp) {
				terminal = terminal || ev.Terminal()
				if !yield(ev, nil) {
					return
				}
			}
		}
		if !terminal && ctx.Err() == nil {
			yield(chat.Event{}, errors.New("kagent: chat ended without a final task state"))
		}
	}
}

// Cancel stops a running task.
func (c *Client) Cancel(ctx context.Context, agent Ref, taskID string) error {
	return c.rpc().Unary(hitl(ctx), a2aSvc+"CancelTask", &a2apb.CancelTaskRequest{Tenant: agent.Tenant(), Id: taskID}, &a2apb.Task{})
}

func paginate(page func(token string) (string, error)) error {
	token, seen := "", map[string]bool{}
	for range maxPageCount {
		next, err := page(token)
		if err != nil || next == "" {
			return err
		}
		if seen[next] {
			return fmt.Errorf("kagent: repeated page token %q", next)
		}
		seen[next] = true
		token = next
	}
	return errors.New("kagent: too many pages")
}

// unary is a typed helper for callers outside this file.
func unary[T proto.Message](ctx context.Context, c *Client, method string, in proto.Message, out T) (T, error) {
	return out, c.rpc().Unary(ctx, method, in, out)
}
