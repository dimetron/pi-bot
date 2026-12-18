package main

import (
	"testing"

	"github.com/dimetron/pi-bot/internal/kagent"
)

func TestGroupAgentsSortsGroupsAndNames(t *testing.T) {
	agents := []kagent.Agent{
		{DisplayName: "Sellboy", Group: "money", Pinned: true},
		{DisplayName: "pi-go", Group: "coding-agents"},
		{DisplayName: "BI", Group: "money"},
		{DisplayName: "Codex", Group: "coding-agents"},
		{DisplayName: "cfo", Group: "money"},
		{DisplayName: "Claude", Group: "coding-agents"},
	}
	got := groupAgents(agents)
	want := map[string][]string{"coding-agents": {"Claude", "Codex", "pi-go"}, "money": {"BI", "cfo", "Sellboy"}}
	if len(got) != 2 || got[0].name != "coding-agents" || got[1].name != "money" {
		t.Fatalf("groups = %+v", got)
	}
	for _, g := range got {
		for i, a := range g.agents {
			if a.DisplayName != want[g.name][i] {
				t.Errorf("%s[%d] = %s, want %s", g.name, i, a.DisplayName, want[g.name][i])
			}
		}
	}
}
