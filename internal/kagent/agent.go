package kagent

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	apiv1 "github.com/kagent-dev/kagent/go/api/gen/kagent/api/v1"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/dimetron/pi-bot/internal/grpcweb"
	"github.com/dimetron/pi-bot/internal/mascot"
)

const (
	// DisplayNameAnnotation carries the human name (e.g. "Chief of Staff").
	DisplayNameAnnotation = "pi-bot/display-name"
	// AvatarLabel holds the mascot picked for an ADK agent as
	// "<shape>.<colour>" (internal/mascot). A label, not an annotation:
	// kagent's UpdateAgent keeps only spec and labels. Only the Agent has it.
	AvatarLabel = "pi-bot/avatar"
	// PinnedLabel marks agents shown first, mirroring Grok's pinned bots.
	PinnedLabel = "pi-bot/pinned"
	// GroupLabel puts an agent in a sidebar group (ops, news, ...). Agents
	// without it are grouped by namespace.
	GroupLabel = "pi-bot/group"
	// PartOfLabel marks objects this repo owns; nothing else is ever updated.
	PartOfLabel = "app.kubernetes.io/part-of"
	PartOfValue = "pi-bot"
)

func parseAgent(a *apiv1.Agent, templates map[Ref]map[string]any) Agent {
	obj := a.GetResource().GetValue().AsMap()
	meta := mapAt(obj, "metadata")
	spec := mapAt(obj, "spec")
	ref := refOf(a.GetRef())
	out := Agent{Ref: ref, DisplayName: ref.Name, Harness: str(mapAt(spec, "harnessRef")["name"])}

	labels := map[string]string{}
	for k, v := range mapAt(meta, "labels") {
		labels[k] = str(v)
	}
	if len(labels) > 0 {
		out.Labels = labels
	}
	out.Pinned = labels[PinnedLabel] == "true"
	out.Managed = labels[PartOfLabel] == PartOfValue
	out.Group = labels[GroupLabel]
	if out.Group == "" {
		out.Group = ref.Namespace
	}
	if dn := str(mapAt(meta, "annotations")[DisplayNameAnnotation]); dn != "" {
		out.DisplayName = dn
	}
	out.Avatar = mascot.FromLabel(labels[AvatarLabel])

	tmpl := mapAt(spec, "template")
	tspec := mapAt(tmpl, "inline")
	if name := str(mapAt(tmpl, "ref")["name"]); name != "" {
		out.Template = name
		tspec = templates[Ref{Namespace: ref.Namespace, Name: name}]
	}
	out.Description = str(tspec["description"])
	out.Instructions = str(tspec["systemPrompt"])
	if mc := mapAt(tspec, "modelConfig"); mc != nil {
		out.ModelConfig = str(mc["name"])
		out.ModelConfigNS = str(mc["namespace"])
	}
	for _, t := range list(tspec["tools"]) {
		if sub := mapAt(asMap(t), "subAgent"); sub != nil {
			out.Subagents = append(out.Subagents, str(sub["name"]))
		}
		if server := str(mapAt(mapAt(asMap(t), "mcp"), "server")["name"]); server != "" {
			out.Tools = append(out.Tools, server)
		}
	}
	out.Revision = str(mapAt(obj, "status")["latestSuccessfulRevision"])

	for _, c := range list(mapAt(obj, "status")["conditions"]) {
		cond := asMap(c)
		if str(cond["type"]) == "Ready" {
			out.Ready = str(cond["status"]) == "True"
			if !out.Ready {
				out.Reason = str(cond["message"])
			}
		}
	}
	return out
}

// Object is a Kubernetes object as kagent's CRUD API carries it.
type Object = map[string]any

// GetAgentObject returns the Agent CR, or nil if it does not exist.
func (c *Client) GetAgentObject(ctx context.Context, ref Ref) (Object, error) {
	out, err := unary(ctx, c, agentSvc+"GetAgent", &apiv1.GetAgentRequest{Ref: ref.pb()}, &apiv1.GetAgentResponse{})
	if isNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out.GetAgent().GetResource().GetValue().AsMap(), nil
}

// GetTemplateObject returns the AgentTemplate CR, or nil if it does not exist.
func (c *Client) GetTemplateObject(ctx context.Context, ref Ref) (Object, error) {
	out, err := unary(ctx, c, templateSvc+"GetAgentTemplate", &apiv1.GetAgentTemplateRequest{Ref: ref.pb()}, &apiv1.GetAgentTemplateResponse{})
	if isNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out.GetAgentTemplate().GetResource().GetValue().AsMap(), nil
}

// groupName is a DNS-1123 label, the same rule as a namespace name.
var groupName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// SetGroup moves a pi-bot agent to another sidebar group by rewriting the
// pi-bot/group label on its Agent and AgentTemplate. Objects pi-bot did not
// create are refused, as everywhere else in this repo.
func (c *Client) SetGroup(ctx context.Context, ref Ref, group string) error {
	if !groupName.MatchString(group) {
		return fmt.Errorf("group %q: use lowercase letters, digits and dashes (max 63)", group)
	}
	agent, err := c.GetAgentObject(ctx, ref)
	if err != nil {
		return err
	}
	if agent == nil {
		return fmt.Errorf("agent %s not found", ref.Tenant())
	}
	if err := relabel(agent, group); err != nil {
		return fmt.Errorf("agent %s: %w", ref.Tenant(), err)
	}
	if err := c.PutAgent(ctx, ref, agent, true); err != nil {
		return err
	}
	// Keep the template's label in step, so pibot-sync sees one group.
	tref := Ref{Namespace: ref.Namespace, Name: str(mapAt(mapAt(mapAt(agent, "spec"), "template"), "ref")["name"])}
	if tref.Name == "" {
		return nil
	}
	tmpl, err := c.GetTemplateObject(ctx, tref)
	if err != nil || tmpl == nil || relabel(tmpl, group) != nil {
		return err
	}
	return c.PutTemplate(ctx, tref, tmpl, true)
}

// SetAvatar stores an ADK agent's mascot ("<shape>/<colour>") in the
// pi-bot/avatar label of its Agent, or removes it for "". Callers validate
// the value (internal/mascot). The AgentTemplate is not touched, so no new
// revision is prepared.
func (c *Client) SetAvatar(ctx context.Context, ref Ref, avatar string) error {
	agent, err := c.GetAgentObject(ctx, ref)
	if err != nil {
		return err
	}
	if agent == nil {
		return fmt.Errorf("agent %s not found", ref.Tenant())
	}
	if err := setLabel(agent, AvatarLabel, mascot.ToLabel(avatar)); err != nil {
		return fmt.Errorf("agent %s: %w", ref.Tenant(), err)
	}
	return c.PutAgent(ctx, ref, agent, true)
}

// relabel sets the group label on a fetched object and strips server-owned
// fields; resourceVersion stays, so the update fails on a concurrent change.
func relabel(obj Object, group string) error {
	meta, err := owned(obj)
	if err != nil {
		return err
	}
	mapAt(meta, "labels")[GroupLabel] = group
	return nil
}

// setLabel sets (or, for "", removes) one label, like relabel.
func setLabel(obj Object, key, value string) error {
	meta, err := owned(obj)
	if err != nil {
		return err
	}
	labels := mapAt(meta, "labels")
	if value == "" {
		delete(labels, key)
	} else {
		labels[key] = value
	}
	return nil
}

// owned refuses objects pi-bot did not create and strips server-owned fields
// for an update. It returns the object's metadata.
func owned(obj Object) (map[string]any, error) {
	meta := mapAt(obj, "metadata")
	if str(mapAt(meta, "labels")[PartOfLabel]) != PartOfValue {
		return nil, errors.New("not managed by pi-bot")
	}
	delete(meta, "managedFields")
	delete(obj, "status")
	return meta, nil
}

// PutAgent creates the Agent, or updates it when update is true.
func (c *Client) PutAgent(ctx context.Context, ref Ref, obj Object, update bool) error {
	res, err := structured("Agent", obj)
	if err != nil {
		return err
	}
	if update {
		_, err = unary(ctx, c, agentSvc+"UpdateAgent", &apiv1.UpdateAgentRequest{Ref: ref.pb(), Resource: res}, &apiv1.UpdateAgentResponse{})
	} else {
		_, err = unary(ctx, c, agentSvc+"CreateAgent", &apiv1.CreateAgentRequest{Ref: ref.pb(), Resource: res}, &apiv1.CreateAgentResponse{})
	}
	return err
}

// PutTemplate creates the AgentTemplate, or updates it when update is true.
func (c *Client) PutTemplate(ctx context.Context, ref Ref, obj Object, update bool) error {
	res, err := structured("AgentTemplate", obj)
	if err != nil {
		return err
	}
	if update {
		_, err = unary(ctx, c, templateSvc+"UpdateAgentTemplate", &apiv1.UpdateAgentTemplateRequest{Ref: ref.pb(), Resource: res}, &apiv1.UpdateAgentTemplateResponse{})
	} else {
		_, err = unary(ctx, c, templateSvc+"CreateAgentTemplate", &apiv1.CreateAgentTemplateRequest{Ref: ref.pb(), Resource: res}, &apiv1.CreateAgentTemplateResponse{})
	}
	return err
}

const apiVersion = "api.kagent.dev/v1alpha3"

func structured(kind string, obj Object) (*apiv1.StructuredObject, error) {
	v, err := structpb.NewStruct(obj)
	if err != nil {
		return nil, err
	}
	return &apiv1.StructuredObject{ApiVersion: apiVersion, Kind: kind, Value: v}, nil
}

func isNotFound(err error) bool {
	var st *grpcweb.Status
	return errors.As(err, &st) && st.Code == 5
}

func mapAt(m map[string]any, key string) map[string]any { return asMap(m[key]) }

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// ModelConfigNamespace is where the agent's ModelConfig lives: the
// reference's namespace, else the agent's own.
func (a Agent) ModelConfigNamespace() string {
	if a.ModelConfigNS != "" {
		return a.ModelConfigNS
	}
	return a.Ref.Namespace
}
