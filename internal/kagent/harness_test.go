package kagent

import "testing"

func TestHarnessIcon(t *testing.T) {
	for _, c := range []struct{ runtime, image, name, want string }{
		{"claude", "", "claude", "claude-code"},
		{"codex", "", "my-coder", "codex"}, // runtime wins over the name
		{"byo", "ghcr.io/dimetron/pi-go-kagent@sha256:c172d976", "pi-go", "pi"},
		{"byo", "registry.local/opencode-agent:1.2", "oc", "opencode"},
		{"byo", "ghcr.io/nousresearch/hermes-agent:latest", "h", "hermes"},
		{"byo", "ghcr.io/openclaw/openclaw:2", "claw", "openclaw"},
		{"byo", "example.com/cursor-cli:1", "c", "cursor"},
		{"", "", "pi", "pi"},
		{"", "", "claude-code", "claude-code"},
		{"kagent", "", "kagent", "adk"}, // kagent's managed runtime is Google ADK
		{"byo", "localhost:5001/kagent-dev/kagent/workflow-agent@sha256:91c2", "writer-critics", ""}, // "kagent" in an image is not ADK
		{"byo", "example.com/my-adk-agent:1", "x", "adk"},
		{"byo", "ghcr.io/x/pipeline:1", "pipeline", ""}, // "pi" must be a whole word
		{"llm-router", "", "llm-router", ""},
	} {
		if got := HarnessIcon(c.runtime, c.image, c.name); got != c.want {
			t.Errorf("HarnessIcon(%q, %q, %q) = %q, want %q", c.runtime, c.image, c.name, got, c.want)
		}
	}
}
