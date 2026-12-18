package roster

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/dimetron/pi-bot/internal/kagent"
)

// API is the subset of the kagent client that Sync needs.
type API interface {
	GetAgentObject(ctx context.Context, ref kagent.Ref) (kagent.Object, error)
	GetTemplateObject(ctx context.Context, ref kagent.Ref) (kagent.Object, error)
	PutAgent(ctx context.Context, ref kagent.Ref, obj kagent.Object, update bool) error
	PutTemplate(ctx context.Context, ref kagent.Ref, obj kagent.Object, update bool) error
	Schedules(ctx context.Context) ([]kagent.Schedule, error)
	CreateSchedule(ctx context.Context, s kagent.Schedule, requestID string) (kagent.Schedule, error)
	UpdateSchedule(ctx context.Context, s kagent.Schedule) (kagent.Schedule, error)
}

// Action is one planned change.
type Action struct {
	Kind   string // create, update, skip, unchanged
	Object string // e.g. "AgentTemplate kagent/cfo"
	Reason string
	apply  func(context.Context) error
}

func (a Action) String() string {
	if a.Reason == "" {
		return fmt.Sprintf("%-9s %s", a.Kind, a.Object)
	}
	return fmt.Sprintf("%-9s %s (%s)", a.Kind, a.Object, a.Reason)
}

// Plan compares the roster with the cluster. It never deletes, never touches
// objects without the pi-bot part-of label, and never edits adopted agents.
func Plan(ctx context.Context, api API, r *Roster, s Settings, only map[string]bool) ([]Action, error) {
	existing, err := api.Schedules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	type key struct {
		agent kagent.Ref
		name  string
	}
	byKey := map[key]kagent.Schedule{}
	for _, e := range existing {
		byKey[key{e.Agent, e.Name}] = e
	}

	var plan []Action
	for _, a := range r.Agents {
		if len(only) > 0 && !only[a.Slug] {
			continue
		}
		ref := a.Ref(s)
		if a.Adopt != "" {
			plan = append(plan, Action{Kind: "skip", Object: "Agent " + ref.Tenant(), Reason: "adopted, not managed here"})
		} else {
			tpl, err := planObject(ctx, "AgentTemplate", ref, a.Template(s), api.GetTemplateObject, api.PutTemplate)
			if err != nil {
				return nil, err
			}
			plan = append(plan, tpl)
			agent, err := planObject(ctx, "Agent", ref, a.AgentObject(s), api.GetAgentObject, api.PutAgent)
			if err != nil {
				return nil, err
			}
			plan = append(plan, agent)
			// A name clash with someone else's agent: its schedules aren't ours
			// either, so don't create or overwrite them.
			if tpl.Kind == "skip" || agent.Kind == "skip" {
				for _, sc := range a.Schedules {
					plan = append(plan, Action{Kind: "skip", Object: fmt.Sprintf("Schedule %s %q", ref.Tenant(), sc.ScheduleName()), Reason: "agent is not owned by pi-bot"})
				}
				continue
			}
		}

		for _, sc := range a.Schedules {
			want := kagent.Schedule{Agent: ref, Name: sc.ScheduleName(), Cron: sc.Cron, TimeZone: sc.TimeZone, Prompt: sc.Prompt, Paused: sc.Paused}
			label := fmt.Sprintf("Schedule %s %q", ref.Tenant(), want.Name)
			have, ok := byKey[key{ref, want.Name}]
			switch {
			case !ok:
				requestID := "pibot-" + a.Slug + "-" + sc.Name
				if len(requestID) > 128 {
					requestID = requestID[:128]
				}
				plan = append(plan, Action{Kind: "create", Object: label, Reason: pausedNote(sc), apply: func(ctx context.Context) error {
					_, err := api.CreateSchedule(ctx, want, requestID)
					return err
				}})
			case have.Cron == want.Cron && have.TimeZone == want.TimeZone && have.Prompt == want.Prompt:
				// Pause state is owned by whoever runs the app; do not flip it back.
				plan = append(plan, Action{Kind: "unchanged", Object: label})
			default:
				upd := have
				upd.Cron, upd.TimeZone, upd.Prompt = want.Cron, want.TimeZone, want.Prompt
				plan = append(plan, Action{Kind: "update", Object: label, Reason: "cron, timezone or prompt changed", apply: func(ctx context.Context) error {
					_, err := api.UpdateSchedule(ctx, upd)
					return err
				}})
			}
		}
	}
	return plan, nil
}

func pausedNote(s Schedule) string {
	if s.Paused {
		return s.Cron + " " + s.TimeZone + ", paused, reconstructed"
	}
	return s.Cron + " " + s.TimeZone + ", active"
}

type getFn func(context.Context, kagent.Ref) (kagent.Object, error)
type putFn func(context.Context, kagent.Ref, kagent.Object, bool) error

func planObject(ctx context.Context, kind string, ref kagent.Ref, want kagent.Object, get getFn, put putFn) (Action, error) {
	label := kind + " " + ref.Tenant()
	have, err := get(ctx, ref)
	if err != nil {
		return Action{}, fmt.Errorf("get %s: %w", label, err)
	}
	if have == nil {
		return Action{Kind: "create", Object: label, apply: func(ctx context.Context) error { return put(ctx, ref, want, false) }}, nil
	}
	meta, _ := have["metadata"].(map[string]any)
	labels, _ := meta["labels"].(map[string]any)
	if labels[kagent.PartOfLabel] != kagent.PartOfValue {
		return Action{Kind: "skip", Object: label, Reason: "exists and is not owned by pi-bot"}, nil
	}
	// Like a schedule's pause state, the group is the roster's initial value;
	// after that it is moved from the app, so a sync keeps the cluster's choice.
	wantLabels := want["metadata"].(map[string]any)["labels"].(map[string]any)
	if g, ok := labels[kagent.GroupLabel]; ok && g != "" {
		wantLabels[kagent.GroupLabel] = g
	}
	// The avatar is picked in the app the same way. kagent replaces all
	// labels on update, so carry the cluster's value instead of dropping it.
	if av, ok := labels[kagent.AvatarLabel]; ok && av != "" {
		wantLabels[kagent.AvatarLabel] = av
	}
	var changed []string
	if !subset(want["spec"], have["spec"]) {
		changed = append(changed, "spec")
	}
	if !subset(wantLabels, labels) || droppedLabel(wantLabels, labels) {
		changed = append(changed, "labels")
	}
	if !subset(want["metadata"].(map[string]any)["annotations"], meta["annotations"]) {
		changed = append(changed, "annotations")
	}
	if len(changed) == 0 {
		return Action{Kind: "unchanged", Object: label}, nil
	}
	// Carry resourceVersion so the update is an optimistic replace. Read it
	// again at apply time: updating an AgentTemplate makes kagent rewrite its
	// Agent's status, so a version taken while planning is stale by the time
	// the Agent update runs (the controller then answers "internal error").
	wantMeta := want["metadata"].(map[string]any)
	return Action{Kind: "update", Object: label, Reason: strings.Join(changed, ", ") + " changed", apply: func(ctx context.Context) error {
		cur, err := get(ctx, ref)
		if err != nil {
			return err
		}
		if rv, ok := asMeta(cur)["resourceVersion"]; ok {
			wantMeta["resourceVersion"] = rv
		}
		return put(ctx, ref, want, true)
	}}, nil
}

// droppedLabel reports a pi-bot/ label the cluster has and the roster no
// longer sets (pinned: true removed). subset alone only checks one way.
func droppedLabel(want, have map[string]any) bool {
	for k := range have {
		if _, ok := want[k]; !ok && strings.HasPrefix(k, "pi-bot/") {
			return true
		}
	}
	return false
}

// Apply runs the plan's create and update actions in order, writing progress to w.
func Apply(ctx context.Context, plan []Action, w io.Writer) error {
	var failed int
	for _, a := range plan {
		if a.apply == nil {
			continue
		}
		if err := a.apply(ctx); err != nil {
			failed++
			fmt.Fprintf(w, "FAILED    %s: %v\n", a.Object, err)
			continue
		}
		fmt.Fprintf(w, "done      %s\n", a)
	}
	if failed > 0 {
		return fmt.Errorf("%d actions failed", failed)
	}
	return nil
}

// subset reports whether every field set in want has the same value in have.
// Fields the server adds (defaults, status) are ignored, and an empty value in
// want matches a field the server dropped.
func subset(want, have any) bool {
	switch w := want.(type) {
	case map[string]any:
		h, _ := have.(map[string]any)
		for k, v := range w {
			hv, ok := h[k]
			if !ok {
				if isEmpty(v) {
					continue
				}
				return false
			}
			if !subset(v, hv) {
				return false
			}
		}
		return true
	case []any:
		h, _ := have.([]any)
		if len(w) != len(h) {
			return false
		}
		for i := range w {
			if !subset(w[i], h[i]) {
				return false
			}
		}
		return true
	default:
		return fmt.Sprint(want) == fmt.Sprint(have)
	}
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func asMeta(obj kagent.Object) map[string]any {
	meta, _ := obj["metadata"].(map[string]any)
	return meta
}
