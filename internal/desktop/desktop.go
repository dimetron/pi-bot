// Package desktop is the API the Mac app's web UI calls through Wails bindings.
// It holds no UI code: every method is plain Go over the kagent client, and
// live chat events go out through Emit, so it is testable without Wails.
package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"iter"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/mascot"
	"github.com/dimetron/pi-bot/internal/sessionlog"
	"github.com/dimetron/pi-bot/internal/settings"
	"github.com/dimetron/pi-bot/internal/watch"
)

// ChatEvent is the payload of the "chat" event: one step of a reply.
const ChatEvent = "chat"

// AgentsEvent says the agent list changed (e.g. an agent moved group).
const AgentsEvent = "agents"

// API is the subset of the kagent client the UI uses.
type API interface {
	User(ctx context.Context) (string, error)
	Agents(ctx context.Context) ([]kagent.Agent, error)
	Sessions(ctx context.Context, agent kagent.Ref) ([]kagent.Session, error)
	DeleteSession(ctx context.Context, id string) error
	History(ctx context.Context, agent kagent.Ref, sessionID string) ([]chat.Message, error)
	Transcript(ctx context.Context, agent kagent.Ref, sessionID string) (kagent.Transcript, error)
	Subscribe(ctx context.Context, agent kagent.Ref, taskID string) iter.Seq2[chat.Event, error]
	CreateSession(ctx context.Context, agent kagent.Ref, requestID, name string) (string, error)
	Send(ctx context.Context, agent kagent.Ref, sessionID, messageID, text string) iter.Seq2[chat.Event, error]
	Respond(ctx context.Context, agent kagent.Ref, sessionID, taskID, messageID string, r chat.Response) iter.Seq2[chat.Event, error]
	Cancel(ctx context.Context, agent kagent.Ref, taskID string) error
	SetGroup(ctx context.Context, agent kagent.Ref, group string) error
	SetAvatar(ctx context.Context, agent kagent.Ref, avatar string) error
	Schedules(ctx context.Context) ([]kagent.Schedule, error)
	SetPaused(ctx context.Context, id string, paused bool) (kagent.Schedule, error)
	Trigger(ctx context.Context, id, requestID string) (kagent.Execution, error)
	Executions(ctx context.Context, scheduleID string, limit int) ([]kagent.Execution, error)
	SessionInfo(ctx context.Context, id string) (kagent.SessionInfo, error)
	Checkpoints(ctx context.Context, sessionID string) ([]kagent.Checkpoint, error)
	CreateCheckpoint(ctx context.Context, agent kagent.Ref, sessionID, requestID string) (kagent.Checkpoint, error)
	WaitCheckpoint(ctx context.Context, id string) (kagent.Checkpoint, error)
	ForkSession(ctx context.Context, checkpointID, requestID string) (string, error)
	RenameSession(ctx context.Context, id, name string) error
	SubstrateSummary(ctx context.Context) (kagent.SubstrateSummary, error)
	SubstrateActors(ctx context.Context) ([]kagent.SubstrateActor, error)
	SubstrateWorkers(ctx context.Context) ([]kagent.SubstrateWorker, error)
}

// Service is bound to the frontend. Exported methods become JS calls.
type Service struct {
	api     API
	url     string
	emit    func(name string, data any)
	watcher *watch.Watcher
	md      goldmark.Markdown

	mu       sync.Mutex
	turns    map[string]*turn
	titles   map[string]string // derived chat names by session id; a first message never changes
	settings SettingsConfig

	// saveMu serialises load-modify-save of the settings file: the main and
	// Settings windows can save at the same time.
	saveMu sync.Mutex

	computerHTTP *http.Client // agent computer control; nil means http.DefaultClient
	feedbackHTTP *http.Client // Langfuse; nil means feedback's default client

	signInCfg     signInConfig // sign-ins (spec 108); zero means the Mac's Chrome
	syncMu        sync.Mutex   // one sign-in sync at a time
	syncedSandbox string       // the sandbox auto-sync last checked, guarded by mu

	substrateMu sync.Mutex // one Substrate refresh at a time; see substrate.go
	substrate   *SubstrateView
	sessions    *sessionlog.Log // local turn log (spec 111); nil logs nothing
	saveDialog  SaveDialog      // native save dialog (spec 116); nil: saving fails

	cache cache // transcripts and agents (spec 115), guarded by its own mutex
}

type turn struct {
	cancel    context.CancelFunc
	agent     kagent.Ref
	sessionID string
	taskID    string
	detached  bool // Detach: stop following, keep the task running (spec 115)
}

// New returns the service. emit delivers events to the UI.
func New(api API, url string, w *watch.Watcher, emit func(string, any)) *Service {
	return &Service{
		api: api, url: url, emit: emit, watcher: w, turns: map[string]*turn{}, titles: map[string]string{},
		md: goldmark.New(goldmark.WithExtensions(extension.GFM)),
	}
}

// SetSessionLog turns on the local session log (spec 111). It's a function,
// not a method, so Wails doesn't bind it for the frontend.
func SetSessionLog(s *Service, l *sessionlog.Log) { s.sessions = l }

func timeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

// Status describes the connection.
type Status struct {
	URL  string `json:"url"`
	User string `json:"user"`
	// Profile names the profile in use ("" while -url or the environment
	// decides); Proxy is the custom proxy's host:port, if any (spec 113).
	Profile string `json:"profile,omitempty"`
	Proxy   string `json:"proxy,omitempty"`
	Source  string `json:"source,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (s *Service) Status() Status {
	ctx, cancel := timeout()
	defer cancel()
	s.mu.Lock()
	st := Status{URL: s.url, Source: s.settings.Source, Proxy: s.settings.Proxy.Host()}
	id, path := s.settings.Profile, s.settings.Path
	s.mu.Unlock()
	if st.Source != "flag" && st.Source != "env" {
		st.Profile = DefaultProfileName
		if saved, err := settings.Load(path); err == nil && path != "" {
			if p, ok := saved.Profile(id); ok {
				st.Profile = p.Name
			}
		}
	}
	user, err := s.api.User(ctx)
	if err != nil {
		st.Error = err.Error()
		if st.Proxy != "" {
			st.Error += " (via proxy " + st.Proxy + ")"
		}
	}
	st.User = user
	return st
}

func (s *Service) Agents() ([]kagent.Agent, error) {
	if a, ok := s.cachedAgents(); ok {
		return a, nil
	}
	ctx, cancel := timeout()
	defer cancel()
	a, err := list(s.api.Agents(ctx))
	if err == nil {
		s.storeAgents(a)
	}
	return a, err
}

// MoveAgent puts a pi-bot agent in another sidebar group (the pi-bot/group label).
func (s *Service) MoveAgent(namespace, name, group string) error {
	ctx, cancel := timeout()
	defer cancel()
	if err := s.api.SetGroup(ctx, kagent.Ref{Namespace: namespace, Name: name}, group); err != nil {
		return err
	}
	s.forgetAgents()
	s.emit(AgentsEvent, nil)
	return nil
}

// SetAvatar stores the mascot of an ADK agent ("<shape>/<colour>", or "" for
// its default) and refreshes the agent list. Agents pi-bot did not create are
// refused by the client.
func (s *Service) SetAvatar(namespace, name, avatar string) error {
	if err := mascot.Validate(avatar); err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	if err := s.api.SetAvatar(ctx, kagent.Ref{Namespace: namespace, Name: name}, avatar); err != nil {
		return err
	}
	s.forgetAgents()
	s.emit(AgentsEvent, nil)
	return nil
}

// AvatarOptions lists the shapes and colours the avatar picker offers.
func (s *Service) AvatarOptions() mascot.Options { return mascot.All() }

// Sessions lists an agent's chats. Chats kagent stores without a name (made
// by older clients, scheduled runs, the A2A API) get a title from their first
// message, as kagent's own UI shows them.
func (s *Service) Sessions(namespace, name string) ([]kagent.Session, error) {
	ctx, cancel := timeout()
	defer cancel()
	agent := kagent.Ref{Namespace: namespace, Name: name}
	sessions, err := list(s.api.Sessions(ctx, agent))
	if err != nil {
		return sessions, err
	}
	s.noteUpdated(sessions)
	s.nameSessions(ctx, agent, sessions)
	return sessions, nil
}

func (s *Service) nameSessions(ctx context.Context, agent kagent.Ref, sessions []kagent.Session) {
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for i := range sessions {
		if sessions[i].Name != "" {
			continue
		}
		s.mu.Lock()
		title, ok := s.titles[sessions[i].ID]
		s.mu.Unlock()
		if ok {
			sessions[i].Name = title
			continue
		}
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			msgs, err := s.api.History(ctx, agent, sessions[i].ID)
			if err != nil {
				return // stays unnamed; the UI says "Untitled"
			}
			for _, m := range msgs {
				if m.Role == chat.RoleUser && strings.TrimSpace(m.Text) != "" {
					sessions[i].Name = chat.Title(m.Text)
					break
				}
			}
			// A chat with no message yet gets its title later: don't cache "".
			if sessions[i].Name != "" {
				s.mu.Lock()
				s.titles[sessions[i].ID] = sessions[i].Name
				s.mu.Unlock()
			}
		})
	}
	wg.Wait()
}

// list turns a nil slice into an empty one. Wails encodes nil as JSON null,
// and the UI maps over every list it gets.
func list[T any](items []T, err error) ([]T, error) {
	if items == nil {
		items = []T{}
	}
	return items, err
}

func (s *Service) DeleteSession(id string) error {
	ctx, cancel := timeout()
	defer cancel()
	return s.api.DeleteSession(ctx, id)
}

// Rendered is a transcript message with its Markdown rendered to HTML.
type Rendered struct {
	chat.Message
	HTML string `json:"html"`
}

// HistoryView is a chat's transcript and the task still running in it, if
// any, which the UI attaches to (spec 115).
type HistoryView struct {
	Messages []Rendered `json:"messages"`
	Running  string     `json:"running,omitempty"`
}

// History loads a chat, from the cache while kagent reports it unchanged.
func (s *Service) History(namespace, name, sessionID string) (HistoryView, error) {
	if v, ok := s.cachedHistory(sessionID); ok {
		return v, nil
	}
	ctx, cancel := timeout()
	defer cancel()
	tr, err := s.api.Transcript(ctx, kagent.Ref{Namespace: namespace, Name: name}, sessionID)
	if err != nil {
		return HistoryView{}, err
	}
	out := make([]Rendered, len(tr.Messages)) // non-nil even when empty
	for i, m := range tr.Messages {
		out[i] = Rendered{Message: m, HTML: s.Markdown(m.Text)}
	}
	v := HistoryView{Messages: out, Running: tr.Running}
	if v.Running == "" {
		s.storeHistory(sessionID, v)
	}
	return v, nil
}

// Markdown renders GFM to HTML. Raw HTML in the source is escaped.
func (s *Service) Markdown(text string) string {
	var b bytes.Buffer
	if err := s.md.Convert([]byte(text), &b); err != nil {
		return ""
	}
	return b.String()
}

// Turn identifies a reply in progress.
type Turn struct {
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
}

// ChatUpdate is one "chat" event sent to the UI.
type ChatUpdate struct {
	MessageID string     `json:"messageId"`
	Event     chat.Event `json:"event"`
	HTML      string     `json:"html,omitempty"`
	// Markdown is the part's source so far, for the bubble's Copy button.
	Markdown string `json:"markdown,omitempty"`
	Error    string `json:"error,omitempty"`
	// Detached: the app stopped following this reply; it goes on in kagent.
	Detached bool `json:"detached,omitempty"`
	Done     bool `json:"done"`
}

// Send starts a reply and returns at once; progress arrives as "chat" events.
// An empty sessionID starts a new conversation.
func (s *Service) Send(namespace, name, sessionID, text string) (Turn, error) {
	if text == "" {
		return Turn{}, errors.New("message is empty")
	}
	agent := kagent.Ref{Namespace: namespace, Name: name}
	messageID := newID()
	if sessionID == "" {
		ctx, cancel := timeout()
		id, err := s.api.CreateSession(ctx, agent, messageID, chat.Title(text))
		cancel()
		if err != nil {
			return Turn{}, err
		}
		sessionID = id
	}
	s.sessions.Append(sessionID, agent.Tenant(), sessionlog.Record{MessageID: messageID, Type: sessionlog.TypeSend, Text: text})
	return s.run(agent, sessionID, messageID, func(ctx context.Context) iter.Seq2[chat.Event, error] {
		return s.api.Send(ctx, agent, sessionID, messageID, text)
	}), nil
}

// Respond answers a paused task (spec 109): an approval or the answers to an
// agent's questions. The resumed turn arrives as "chat" events, like Send's.
func (s *Service) Respond(namespace, name, sessionID, taskID string, r chat.Response) (Turn, error) {
	if err := r.Validate(); err != nil {
		return Turn{}, err
	}
	if sessionID == "" || taskID == "" {
		return Turn{}, errors.New("the paused chat has no session or task id")
	}
	agent := kagent.Ref{Namespace: namespace, Name: name}
	messageID := newID()
	s.sessions.Append(sessionID, agent.Tenant(), sessionlog.Record{MessageID: messageID, Type: sessionlog.TypeRespond, TaskID: taskID, Response: &r})
	return s.run(agent, sessionID, messageID, func(ctx context.Context) iter.Seq2[chat.Event, error] {
		return s.api.Respond(ctx, agent, sessionID, taskID, messageID, r)
	}), nil
}

// run streams one turn in the background and emits it as "chat" events.
func (s *Service) run(agent kagent.Ref, sessionID, messageID string, events func(context.Context) iter.Seq2[chat.Event, error]) Turn {
	return s.runTask(agent, sessionID, messageID, "", events)
}

// runTask is run for a turn whose task may already be known (Attach). A
// stream that drops before the turn ends is reopened (spec 115): through
// Subscribe once the task id is known, else by repeating the call, which
// kagent maps to the task that already took the same message id.
func (s *Service) runTask(agent kagent.Ref, sessionID, messageID, taskID string, events func(context.Context) iter.Seq2[chat.Event, error]) Turn {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	t := &turn{cancel: cancel, agent: agent, sessionID: sessionID, taskID: taskID}
	logRec := func(r sessionlog.Record) {
		r.MessageID = messageID
		s.sessions.Append(sessionID, agent.Tenant(), r)
	}
	s.mu.Lock()
	s.turns[messageID] = t
	s.mu.Unlock()
	s.forgetHistory(sessionID)

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.turns, messageID)
			s.mu.Unlock()
			s.forgetHistory(sessionID) // the chat changed; don't serve the old copy
		}()
		parts := newPartStream()
		open := events
		for attempt := 0; ; {
			err, done := s.pump(ctx, t, messageID, parts, open(ctx), logRec, &attempt)
			if done {
				return
			}
			s.mu.Lock()
			detached, task := t.detached, t.taskID
			s.mu.Unlock()
			if ctx.Err() == nil && retryable(err) && attempt < len(reconnectDelays) {
				logRec(sessionlog.Record{Type: TypeReconnect, TaskID: task, Error: err.Error()})
				s.emit(ChatEvent, ChatUpdate{MessageID: messageID, Event: reconnecting(attempt + 1)})
				select {
				case <-ctx.Done():
				case <-time.After(reconnectDelays[attempt]):
				}
				attempt++
				if ctx.Err() == nil {
					if task != "" {
						open = func(ctx context.Context) iter.Seq2[chat.Event, error] { return s.api.Subscribe(ctx, agent, task) }
					}
					continue
				}
				s.mu.Lock()
				detached = t.detached
				s.mu.Unlock()
			}
			if detached {
				s.emit(ChatEvent, ChatUpdate{MessageID: messageID, Detached: true, Done: true})
				return
			}
			msg := "Stopped."
			if err != nil && ctx.Err() != context.Canceled {
				msg = err.Error()
			}
			if err == nil {
				err = ctx.Err()
			}
			logRec(sessionlog.Record{Type: sessionlog.TypeError, Error: err.Error()})
			s.emit(ChatEvent, ChatUpdate{MessageID: messageID, Error: msg, Done: true})
			return
		}
	}()
	return Turn{SessionID: sessionID, MessageID: messageID}
}

// pump emits one stream's events. done means the turn ended (a terminal
// event); otherwise err says why the stream stopped early.
func (s *Service) pump(ctx context.Context, t *turn, messageID string, parts *partStream, events iter.Seq2[chat.Event, error], logRec func(sessionlog.Record), attempt *int) (error, bool) {
	for ev, err := range events {
		if err != nil {
			return err, false
		}
		*attempt = 0                                                      // progress: a later drop starts the backoff again
		logRec(sessionlog.Record{Type: sessionlog.TypeEvent, Event: &ev}) // raw, before de-duplication
		up := ChatUpdate{MessageID: messageID, Event: ev}
		switch ev.Kind {
		case chat.EventTask:
			s.mu.Lock()
			t.taskID = ev.TaskID
			s.mu.Unlock()
		case chat.EventDelta:
			md, ok := parts.add(ev.PartID, ev.Text, ev.Append)
			if !ok {
				continue // the UI already shows this
			}
			up.HTML, up.Markdown = s.Markdown(md), md
		}
		up.Done = ev.Terminal()
		if up.Done {
			for part, md := range parts.finish() {
				s.emit(ChatEvent, ChatUpdate{MessageID: messageID, Event: chat.Event{Kind: chat.EventDelta, PartID: part}, HTML: s.Markdown(md), Markdown: md})
			}
		}
		s.emit(ChatEvent, up)
		if up.Done {
			return nil, true
		}
	}
	if ctx.Err() != nil {
		return ctx.Err(), false
	}
	// kagent.stream reports a stream without a final state as an error, so
	// this is only a source that ended quietly: treat it as a drop.
	return errors.New("kagent: chat ended without a final task state"), false
}

// Stop cancels a reply in progress, including the server-side task.
func (s *Service) Stop(messageID string) error {
	s.mu.Lock()
	t := s.turns[messageID]
	var taskID string
	if t != nil {
		taskID = t.taskID
	}
	s.mu.Unlock()
	if t == nil {
		return nil
	}
	s.sessions.Append(t.sessionID, t.agent.Tenant(), sessionlog.Record{MessageID: messageID, Type: sessionlog.TypeStop, TaskID: taskID})
	if taskID != "" {
		ctx, cancel := timeout()
		defer cancel()
		if err := s.api.Cancel(ctx, t.agent, taskID); err != nil {
			t.cancel()
			return err
		}
	}
	t.cancel()
	return nil
}

func (s *Service) Schedules() ([]kagent.Schedule, error) {
	ctx, cancel := timeout()
	defer cancel()
	return list(s.api.Schedules(ctx))
}

func (s *Service) SetPaused(id string, paused bool) (kagent.Schedule, error) {
	ctx, cancel := timeout()
	defer cancel()
	return s.api.SetPaused(ctx, id, paused)
}

func (s *Service) RunNow(id string) (kagent.Execution, error) {
	ctx, cancel := timeout()
	defer cancel()
	return s.api.Trigger(ctx, id, newID())
}

func (s *Service) Executions(scheduleID string) ([]kagent.Execution, error) {
	ctx, cancel := timeout()
	defer cancel()
	return list(s.api.Executions(ctx, scheduleID, 20))
}

// Log writes a frontend diagnostic (uncaught errors, connection state) to the app log.
func (s *Service) Log(message string) {
	log.Printf("ui: %s", message)
}

// Alerts lists finished scheduled runs seen since the app started.
func (s *Service) Alerts() []watch.Alert {
	alerts, _ := list(s.watcher.Alerts())
	return alerts
}

// MarkRead marks an alert (or all, with "") as read.
func (s *Service) MarkRead(id string) {
	s.watcher.MarkRead(id)
	s.emit("alerts", s.watcher.Unread())
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
