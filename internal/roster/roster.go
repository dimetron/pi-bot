// Package roster loads a roster file (deploy/roster.yaml by default, see
// examples/roster.yaml) and renders it into kagent objects.
//
// The roster is the git source of truth for the agent team recreated from the
// Grok Bot backup: one entry per agent, each with its schedules.
package roster

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/mascot"
)

type Roster struct {
	Agents []Agent `yaml:"agents"`
}

type Agent struct {
	Slug        string `yaml:"slug"`
	DisplayName string `yaml:"displayName"`
	GrokID      string `yaml:"grokId"`
	Pinned      bool   `yaml:"pinned"`
	Group       string `yaml:"group"` // sidebar group, written as the pi-bot/group label
	// Avatar is the initial mascot of an ADK agent, "<shape>/<colour>"
	// (internal/mascot), written as the pi-bot/avatar label on the Agent,
	// stored as "<shape>.<colour>".
	Avatar string `yaml:"avatar"`
	// Harness and ModelConfig override Settings for this agent, e.g. the
	// claude/codex runtimes, which need a provider those adapters support.
	Harness     string `yaml:"harness"`
	ModelConfig string `yaml:"modelConfig"`
	// Egress lists extra EgressPolicies beyond the ones its tools imply
	// (deploy/egress.yaml), e.g. download hosts for the coding agents.
	Egress        []string   `yaml:"egress"`
	Adopt         string     `yaml:"adopt"`
	Description   string     `yaml:"description"`
	Reconstructed bool       `yaml:"reconstructed"`
	Tools         []string   `yaml:"tools"`
	SystemPrompt  string     `yaml:"systemPrompt"`
	Schedules     []Schedule `yaml:"schedules"`
}

type Schedule struct {
	Name          string `yaml:"name"`
	DisplayName   string `yaml:"displayName"`
	Cron          string `yaml:"cron"`
	TimeZone      string `yaml:"timeZone"`
	Paused        bool   `yaml:"paused"`
	Reconstructed bool   `yaml:"reconstructed"`
	Prompt        string `yaml:"prompt"`
}

// Settings are the cluster objects every rendered agent points at.
type Settings struct {
	Namespace   string
	ModelConfig string
	Harness     string
	// Egress maps a RemoteMCPServer name to the EgressPolicy it needs.
	Egress map[string]string
}

// DefaultSettings match a stock kagent install.
var DefaultSettings = Settings{
	Namespace:   "kagent",
	ModelConfig: "default-model-config",
	Harness:     "kagent",
	Egress:      map[string]string{"github-mcp": "github-egress", "linear-mcp": "linear-egress"},
}

var (
	dns1123      = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	knownTool    = map[string]bool{"tavily-mcp": true, "exa-mcp": true, "github-mcp": true, "linear-mcp": true, "kagent-api": true, "mcp-desktop": true}
	knownHarness = map[string]bool{"kagent": true, "claude": true, "codex": true}
)

const maxPrompt = 32 << 10

// Load reads and validates a roster file.
func Load(path string) (*Roster, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Roster
	if err := yaml.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, r.Validate()
}

// Validate checks names, crons and limits kagent enforces server-side.
func (r *Roster) Validate() error {
	var errs []string
	slugs := map[string]bool{}
	for _, a := range r.Agents {
		bad := func(format string, args ...any) { errs = append(errs, a.Slug+": "+fmt.Sprintf(format, args...)) }
		if !dns1123.MatchString(a.Slug) || len(a.Slug) > 63 {
			bad("slug is not DNS-1123")
		}
		if slugs[a.Slug] {
			bad("duplicate slug")
		}
		slugs[a.Slug] = true
		if a.Adopt == "" && strings.TrimSpace(a.SystemPrompt) == "" {
			bad("systemPrompt is empty")
		}
		if a.Group != "" && (a.Adopt != "" || !dns1123.MatchString(a.Group) || len(a.Group) > 63) {
			bad("group must be a DNS-1123 label and is not applied to adopted agents")
		}
		if err := mascot.Validate(a.Avatar); err != nil {
			bad("%v", err)
		} else if a.Avatar != "" && a.Adopt != "" {
			bad("avatar is not applied to adopted agents")
		} else if a.Avatar != "" && a.Harness != "" && a.Harness != "kagent" {
			bad("avatar is shown only for agents on the kagent (ADK) harness, not %q", a.Harness)
		}
		for _, t := range a.Tools {
			if !knownTool[t] {
				bad("unknown tool %q", t)
			}
		}
		if a.Harness != "" && !knownHarness[a.Harness] {
			bad("unknown harness %q", a.Harness)
		}
		for _, e := range a.Egress {
			if !dns1123.MatchString(e) {
				bad("egress policy %q is not a DNS-1123 name", e)
			}
		}
		names := map[string]bool{}
		for _, s := range a.Schedules {
			if names[s.Name] {
				bad("duplicate schedule %q", s.Name)
			}
			names[s.Name] = true
			if err := validCron(s.Cron); err != nil {
				bad("schedule %q: %v", s.Name, err)
			}
			if strings.TrimSpace(s.Prompt) == "" || len(s.Prompt) > maxPrompt {
				bad("schedule %q: prompt must be 1..%d bytes", s.Name, maxPrompt)
			}
			if s.TimeZone == "" {
				bad("schedule %q: timeZone is required", s.Name)
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("roster invalid:\n  %s", strings.Join(errs, "\n  "))
	}
	return nil
}

func validCron(expr string) error {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return fmt.Errorf("cron %q must have 5 fields", expr)
	}
	for _, f := range fields {
		if strings.HasPrefix(f, "@") {
			return fmt.Errorf("cron macros are not supported")
		}
		for _, part := range strings.FieldsFunc(f, func(r rune) bool { return r == ',' || r == '-' || r == '/' }) {
			if part == "*" {
				continue
			}
			if _, err := strconv.Atoi(part); err != nil {
				return fmt.Errorf("cron field %q is not numeric", f)
			}
		}
	}
	return nil
}

// Ref is the cluster agent this entry maps to: the adopted one, or its own slug.
func (a Agent) Ref(s Settings) kagent.Ref {
	name := a.Slug
	if a.Adopt != "" {
		name = a.Adopt
	}
	return kagent.Ref{Namespace: s.Namespace, Name: name}
}

func (a Agent) metadata(s Settings) map[string]any {
	labels := map[string]any{kagent.PartOfLabel: kagent.PartOfValue}
	if a.Pinned {
		labels[kagent.PinnedLabel] = "true"
	}
	if a.Group != "" {
		labels[kagent.GroupLabel] = a.Group
	}
	return map[string]any{
		"name": a.Slug, "namespace": s.Namespace, "labels": labels,
		"annotations": map[string]any{
			kagent.DisplayNameAnnotation: a.DisplayName,
			"pi-bot/grok-id":             a.GrokID,
			"pi-bot/reconstructed":       strconv.FormatBool(a.Reconstructed),
		},
	}
}

// Template renders the AgentTemplate object.
func (a Agent) Template(s Settings) kagent.Object {
	tools := []any{}
	for _, t := range a.Tools {
		tools = append(tools, map[string]any{"mcp": map[string]any{"server": map[string]any{"kind": "RemoteMCPServer", "name": t}}})
	}
	return kagent.Object{
		"apiVersion": "api.kagent.dev/v1alpha3",
		"kind":       "AgentTemplate",
		"metadata":   a.metadata(s),
		"spec": map[string]any{
			"description":  a.Description,
			"modelConfig":  map[string]any{"name": or(a.ModelConfig, s.ModelConfig)},
			"systemPrompt": a.SystemPrompt,
			"tools":        tools,
		},
	}
}

func or(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// AgentObject renders the Agent object that binds the template to the harness.
func (a Agent) AgentObject(s Settings) kagent.Object {
	spec := map[string]any{
		"harnessRef": map[string]any{"name": or(a.Harness, s.Harness)},
		"template":   map[string]any{"ref": map[string]any{"name": a.Slug}},
	}
	// Always set, even empty: a sync must see when the roster drops the last
	// policy, or the old egress grant would stay in the cluster.
	egress := []any{}
	seen := map[string]bool{}
	for _, t := range a.Tools {
		if p := s.Egress[t]; p != "" && !seen[p] {
			seen[p] = true
			egress = append(egress, map[string]any{"name": p})
		}
	}
	for _, p := range a.Egress {
		if !seen[p] {
			seen[p] = true
			egress = append(egress, map[string]any{"name": p})
		}
	}
	spec["egressPolicyRefs"] = egress
	meta := a.metadata(s)
	if a.Avatar != "" {
		meta["labels"].(map[string]any)[kagent.AvatarLabel] = mascot.ToLabel(a.Avatar)
	}
	return kagent.Object{
		"apiVersion": "api.kagent.dev/v1alpha3",
		"kind":       "Agent",
		"metadata":   meta,
		"spec":       spec,
	}
}

// ScheduleName is the kagent ScheduledRun name for s, which is also its sync key.
func (s Schedule) ScheduleName() string {
	if s.DisplayName != "" {
		return s.DisplayName
	}
	return s.Name
}
