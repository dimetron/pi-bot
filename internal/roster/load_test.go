package roster

import "testing"

// The example roster must always load.
func TestExampleRosterLoads(t *testing.T) {
	r, err := Load("../../examples/roster.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Agents) != 3 {
		t.Fatalf("agents = %d, want 3", len(r.Agents))
	}
}
