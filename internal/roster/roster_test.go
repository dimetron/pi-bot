package roster

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/dimetron/pi-bot/internal/kagent"
)

type fakeAPI struct {
	agents, templates map[kagent.Ref]kagent.Object
	schedules         []kagent.Schedule
	created           []string
	updated           []string
}

func newFake() *fakeAPI {
	return &fakeAPI{agents: map[kagent.Ref]kagent.Object{}, templates: map[kagent.Ref]kagent.Object{}}
}

func (f *fakeAPI) GetAgentObject(_ context.Context, r kagent.Ref) (kagent.Object, error) {
	return f.agents[r], nil
}
func (f *fakeAPI) GetTemplateObject(_ context.Context, r kagent.Ref) (kagent.Object, error) {
	return f.templates[r], nil
}
func (f *fakeAPI) PutAgent(_ context.Context, r kagent.Ref, o kagent.Object, update bool) error {
	f.record("Agent "+r.Name, update)
	if old := f.agents[r]; update && old != nil {
		// Like kagent's UpdateAgent: only spec and labels change.
		o["metadata"].(map[string]any)["annotations"] = old["metadata"].(map[string]any)["annotations"]
	}
	f.agents[r] = o
	return nil
}
func (f *fakeAPI) PutTemplate(_ context.Context, r kagent.Ref, o kagent.Object, update bool) error {
	f.record("AgentTemplate "+r.Name, update)
	f.templates[r] = o
	return nil
}
func (f *fakeAPI) Schedules(context.Context) ([]kagent.Schedule, error) { return f.schedules, nil }
func (f *fakeAPI) CreateSchedule(_ context.Context, s kagent.Schedule, _ string) (kagent.Schedule, error) {
	f.record("Schedule "+s.Name, false)
	f.schedules = append(f.schedules, s)
	return s, nil
}
func (f *fakeAPI) UpdateSchedule(_ context.Context, s kagent.Schedule) (kagent.Schedule, error) {
	f.record("Schedule "+s.Name, true)
	return s, nil
}
func (f *fakeAPI) record(what string, update bool) {
	if update {
		f.updated = append(f.updated, what)
	} else {
		f.created = append(f.created, what)
	}
}

func sample() *Roster {
	return &Roster{Agents: []Agent{
		{Slug: "cfo", DisplayName: "CFO - FInance", Pinned: true, Group: "money", SystemPrompt: "You are the CFO.", Tools: []string{"github-mcp", "tavily-mcp"},
			Schedules: []Schedule{{Name: "monthly", DisplayName: "Monthly investment", Cron: "5 9 1 * *", TimeZone: "Europe/Prague", Paused: true, Prompt: "Suggest."}}},
		{Slug: "kagent-gh", Adopt: "kagent-gh",
			Schedules: []Schedule{{Name: "digest", Cron: "0 18 * * 1-5", TimeZone: "Europe/Prague", Prompt: "Digest."}}},
	}}
}

func TestValidate(t *testing.T) {
	if err := sample().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := &Roster{Agents: []Agent{
		{Slug: "Bad_Slug", SystemPrompt: "x", Tools: []string{"gmail"}, Schedules: []Schedule{
			{Name: "a", Cron: "@daily * * * *", TimeZone: "UTC", Prompt: "p"},
			{Name: "a", Cron: "0 8 * *", Prompt: ""},
		}},
		{Slug: "empty"},
		{Slug: "adopted", Adopt: "x", Group: "dev"},
	}}
	err := bad.Validate()
	for _, want := range []string{"DNS-1123", "unknown tool", "macros", "5 fields", "duplicate schedule", "timeZone", "systemPrompt is empty", "group must be"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestRenderTemplateAndAgent(t *testing.T) {
	a := sample().Agents[0]
	tmpl := a.Template(DefaultSettings)
	spec := tmpl["spec"].(map[string]any)
	if spec["systemPrompt"] != "You are the CFO." || spec["modelConfig"].(map[string]any)["name"] != "default-model-config" {
		t.Fatalf("spec = %v", spec)
	}
	if n := len(spec["tools"].([]any)); n != 2 {
		t.Fatalf("tools = %d", n)
	}
	meta := tmpl["metadata"].(map[string]any)
	if meta["labels"].(map[string]any)[kagent.GroupLabel] != "money" {
		t.Fatalf("group label missing: %v", meta)
	}
	if meta["labels"].(map[string]any)[kagent.PinnedLabel] != "true" || meta["annotations"].(map[string]any)[kagent.DisplayNameAnnotation] != "CFO - FInance" {
		t.Fatalf("metadata = %v", meta)
	}
	ag := a.AgentObject(DefaultSettings)["spec"].(map[string]any)
	if ag["harnessRef"].(map[string]any)["name"] != "kagent" || len(ag["egressPolicyRefs"].([]any)) != 1 {
		t.Fatalf("agent spec = %v", ag)
	}
}

func TestPerAgentHarnessAndModelConfig(t *testing.T) {
	a := Agent{Slug: "codex", SystemPrompt: "x", Harness: "codex", ModelConfig: "codex-ollama"}
	if got := a.AgentObject(DefaultSettings)["spec"].(map[string]any)["harnessRef"].(map[string]any)["name"]; got != "codex" {
		t.Fatalf("harness = %v", got)
	}
	if got := a.Template(DefaultSettings)["spec"].(map[string]any)["modelConfig"].(map[string]any)["name"]; got != "codex-ollama" {
		t.Fatalf("modelConfig = %v", got)
	}
	if err := (&Roster{Agents: []Agent{{Slug: "x", SystemPrompt: "x", Harness: "nope"}}}).Validate(); err == nil || !strings.Contains(err.Error(), "unknown harness") {
		t.Fatalf("err = %v", err)
	}
}

func TestPlanCreatesThenIsIdempotent(t *testing.T) {
	ctx := context.Background()
	api := newFake()
	r := sample()
	plan, err := Plan(ctx, api, r, DefaultSettings, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Apply(ctx, plan, &out); err != nil {
		t.Fatal(err)
	}
	if len(api.created) != 4 { // template, agent, 2 schedules
		t.Fatalf("created = %v", api.created)
	}
	if _, ok := api.agents[kagent.Ref{Namespace: "kagent", Name: "kagent-gh"}]; ok {
		t.Fatal("adopted agent must not be written")
	}
	plan, err = Plan(ctx, api, r, DefaultSettings, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range plan {
		if a.Kind == "create" || a.Kind == "update" {
			t.Errorf("second plan not idempotent: %s", a)
		}
	}
}

func TestPlanSkipsForeignObjects(t *testing.T) {
	api := newFake()
	ref := kagent.Ref{Namespace: "kagent", Name: "cfo"}
	api.templates[ref] = kagent.Object{"metadata": map[string]any{"name": "cfo"}, "spec": map[string]any{}}
	plan, err := Plan(context.Background(), api, sample(), DefaultSettings, map[string]bool{"cfo": true})
	if err != nil {
		t.Fatal(err)
	}
	if plan[0].Kind != "skip" || !strings.Contains(plan[0].Reason, "not owned") {
		t.Fatalf("plan[0] = %s", plan[0])
	}
}

func TestPlanLeavesSchedulesOfForeignAgentsAlone(t *testing.T) {
	api := newFake()
	ref := kagent.Ref{Namespace: "kagent", Name: "cfo"}
	api.agents[ref] = kagent.Object{"metadata": map[string]any{"name": "cfo"}, "spec": map[string]any{}}
	api.schedules = []kagent.Schedule{{ID: "s1", Agent: ref, Name: "Monthly investment", Cron: "0 1 * * *", TimeZone: "UTC", Prompt: "theirs"}}
	plan, err := Plan(context.Background(), api, sample(), DefaultSettings, map[string]bool{"cfo": true})
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(context.Background(), plan, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(api.updated) != 0 || len(api.created) != 1 { // only the template, which doesn't exist yet
		t.Fatalf("created = %v updated = %v plan = %v", api.created, api.updated, plan)
	}
	if last := plan[len(plan)-1]; last.Kind != "skip" || !strings.Contains(last.Object, "Schedule") {
		t.Fatalf("schedule action = %s", last)
	}
}

func TestPlanUpdatesChangedSchedulePreservingPause(t *testing.T) {
	api := newFake()
	api.schedules = []kagent.Schedule{{ID: "s1", Agent: kagent.Ref{Namespace: "kagent", Name: "kagent-gh"}, Name: "digest", Cron: "0 17 * * 1-5", TimeZone: "Europe/Prague", Prompt: "Digest.", Paused: true}}
	plan, err := Plan(context.Background(), api, sample(), DefaultSettings, map[string]bool{"kagent-gh": true})
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(context.Background(), plan, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(api.updated) != 1 {
		t.Fatalf("updated = %v plan = %v", api.updated, plan)
	}
}

func TestSubsetIgnoresServerDefaults(t *testing.T) {
	want := map[string]any{"tools": []any{}, "modelConfig": map[string]any{"name": "m"}, "items": []any{map[string]any{"a": "1"}}}
	have := map[string]any{"modelConfig": map[string]any{"name": "m", "namespace": "kagent"}, "items": []any{map[string]any{"a": "1", "b": true}}, "extra": 1}
	if !subset(want, have) {
		t.Fatal("server defaults should not count as drift")
	}
	have["modelConfig"] = map[string]any{"name": "other"}
	if subset(want, have) {
		t.Fatal("changed value must count as drift")
	}
}

func TestPlanKeepsGroupMovedInTheApp(t *testing.T) {
	ctx := context.Background()
	api := newFake()
	r := sample()
	plan, _ := Plan(ctx, api, r, DefaultSettings, map[string]bool{"cfo": true})
	if err := Apply(ctx, plan, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	// The user moves cfo to "ops" from the app.
	ref := kagent.Ref{Namespace: "kagent", Name: "cfo"}
	for _, o := range []kagent.Object{api.agents[ref], api.templates[ref]} {
		o["metadata"].(map[string]any)["labels"].(map[string]any)[kagent.GroupLabel] = "ops"
	}
	plan, err := Plan(ctx, api, r, DefaultSettings, map[string]bool{"cfo": true})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range plan {
		if a.Kind == "update" {
			t.Errorf("sync would undo the move: %s", a)
		}
	}
}

func TestExtraEgressPolicies(t *testing.T) {
	a := Agent{Slug: "claude", SystemPrompt: "x", Tools: []string{"github-mcp"}, Egress: []string{"coding-downloads-egress", "github-egress"}}
	refs := a.AgentObject(DefaultSettings)["spec"].(map[string]any)["egressPolicyRefs"].([]any)
	if len(refs) != 2 || refs[0].(map[string]any)["name"] != "github-egress" || refs[1].(map[string]any)["name"] != "coding-downloads-egress" {
		t.Fatalf("refs = %v (tool policy first, extras after, no duplicates)", refs)
	}
	if err := (&Roster{Agents: []Agent{{Slug: "x", SystemPrompt: "x", Egress: []string{"Bad_Name"}}}}).Validate(); err == nil {
		t.Fatal("want a validation error for a bad policy name")
	}
}

// The resourceVersion sent with an update is the one current at apply time.
func TestUpdateUsesResourceVersionAtApplyTime(t *testing.T) {
	ctx := context.Background()
	api := newFake()
	r := sample()
	only := map[string]bool{"cfo": true}
	plan, _ := Plan(ctx, api, r, DefaultSettings, only)
	if err := Apply(ctx, plan, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	ref := kagent.Ref{Namespace: "kagent", Name: "cfo"}
	api.agents[ref]["metadata"].(map[string]any)["resourceVersion"] = "1"
	r.Agents[0].Egress = []string{"extra-egress"}
	plan, _ = Plan(ctx, api, r, DefaultSettings, only)
	api.agents[ref]["metadata"].(map[string]any)["resourceVersion"] = "2" // status written after planning
	if err := Apply(ctx, plan, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if rv := api.agents[ref]["metadata"].(map[string]any)["resourceVersion"]; rv != "2" {
		t.Fatalf("update sent resourceVersion %v, want the current 2", rv)
	}
}

func TestAvatarValidateRenderAndKeepAppChoice(t *testing.T) {
	bad := &Roster{Agents: []Agent{
		{Slug: "a", SystemPrompt: "x", Avatar: "circle/cyan"},
		{Slug: "b", Adopt: "b", Avatar: "round/teal"},
		{Slug: "c", SystemPrompt: "x", Harness: "claude", Avatar: "round/teal"},
	}}
	err := bad.Validate()
	for _, want := range []string{`avatar "circle/cyan"`, "avatar is not applied to adopted", "only for agents on the kagent"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}

	ctx := context.Background()
	api := newFake()
	r := sample()
	r.Agents[0].Avatar = "flower/orange"
	only := map[string]bool{"cfo": true}
	ref := kagent.Ref{Namespace: "kagent", Name: "cfo"}
	plan, _ := Plan(ctx, api, r, DefaultSettings, only)
	if err := Apply(ctx, plan, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	lbl := func(o kagent.Object) map[string]any { return o["metadata"].(map[string]any)["labels"].(map[string]any) }
	if lbl(api.agents[ref])[kagent.AvatarLabel] != "flower.orange" {
		t.Fatalf("agent labels = %v", lbl(api.agents[ref]))
	}
	if _, ok := lbl(api.templates[ref])[kagent.AvatarLabel]; ok {
		t.Fatal("the template must not carry the avatar")
	}

	// The user picks another avatar in the app: no drift, and an update for
	// another reason keeps the app's choice.
	lbl(api.agents[ref])[kagent.AvatarLabel] = "hex.blue"
	plan, _ = Plan(ctx, api, r, DefaultSettings, only)
	for _, a := range plan {
		if a.Kind == "update" {
			t.Errorf("sync would undo the avatar: %s", a)
		}
	}
	r.Agents[0].Egress = []string{"extra-egress"}
	plan, _ = Plan(ctx, api, r, DefaultSettings, only)
	if err := Apply(ctx, plan, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if got := lbl(api.agents[ref])[kagent.AvatarLabel]; got != "hex.blue" {
		t.Fatalf("avatar after update = %v, want the app's hex.blue", got)
	}
}

func TestPlanRevokesDroppedEgressAndPin(t *testing.T) {
	ctx := context.Background()
	api := newFake()
	r := sample()
	r.Agents = r.Agents[:1] // cfo: pinned, tools with egress
	r.Agents[0].Egress = []string{"github-egress"}
	plan, err := Plan(ctx, api, r, DefaultSettings, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, plan, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	r.Agents[0].Egress, r.Agents[0].Tools, r.Agents[0].Pinned = nil, nil, false
	plan, err = Plan(ctx, api, r, DefaultSettings, nil)
	if err != nil {
		t.Fatal(err)
	}
	var reason string
	for _, a := range plan {
		if a.Object == "Agent kagent/cfo" {
			reason = a.Kind + " " + a.Reason
		}
	}
	if !strings.Contains(reason, "spec") || !strings.Contains(reason, "labels") {
		t.Fatalf("Agent action = %q, want an update of spec and labels; plan = %v", reason, plan)
	}
}
