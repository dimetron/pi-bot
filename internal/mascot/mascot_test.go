package mascot

import "testing"

func TestValidate(t *testing.T) {
	for _, ok := range []string{"", "round/teal", "gourd/brown", "flower/orange"} {
		if err := Validate(ok); err != nil {
			t.Errorf("Validate(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"round", "round/", "/teal", "circle/teal", "round/cyan", "round/teal/x", "Round/Teal"} {
		if Validate(bad) == nil {
			t.Errorf("Validate(%q) accepted", bad)
		}
	}
}

// Pinned vectors: changing the hash or the lists changes every default.
func TestDefault(t *testing.T) {
	for _, c := range []struct{ ns, name, want string }{
		{"kagent", "chief-of-staff", "splat/red"},
		{"kagent", "cfo", "flower/teal"},
		{"kagent", "news-bot", "shield/green"},
	} {
		if got := Default(c.ns, c.name); got != c.want || Validate(got) != nil {
			t.Errorf("Default(%s/%s) = %q", c.ns, c.name, got)
		}
	}
	// Stable across calls and distinct inputs spread over the lists.
	seen := map[string]bool{}
	for _, n := range []string{"cfo", "bi", "secunit", "news-bot", "alg-bot", "ani", "book-worm", "cncf-events"} {
		seen[Default("kagent", n)] = true
	}
	if len(seen) < 4 {
		t.Errorf("defaults poorly spread: %v", seen)
	}
}

func TestResolve(t *testing.T) {
	if got := Resolve("hex/blue", "kagent", "x"); got != "hex/blue" {
		t.Errorf("valid stored value not kept: %q", got)
	}
	if got := Resolve("nope", "kagent", "x"); got != Default("kagent", "x") {
		t.Errorf("invalid stored value not defaulted: %q", got)
	}
}

func TestLabelRoundTrip(t *testing.T) {
	if l := ToLabel("flower/orange"); l != "flower.orange" || FromLabel(l) != "flower/orange" {
		t.Fatalf("label = %q", l)
	}
}
