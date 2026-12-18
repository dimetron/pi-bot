// Command context-ext-repos clones the external repos agents read for context
// into tmp/ (gitignored). Clones are shallow; re-running pulls branch clones
// and leaves tag clones alone.
//
//	go run ./scripts/context-ext-repos
//
// Tag clones match the versions pinned in go.mod and AGENTS.md §3. Bump them together.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// repo is one clone: url into tmp/<dir>, at tag if set, else the default branch.
type repo struct{ url, dir, tag string }

var repos = []repo{
	// --- Platform we deploy onto (§4) ---

	// agentgateway: the gateway on the k3s host (v1.7.0 there).
	{"git@github.com:agentgateway/agentgateway.git", "agentgateway/agentgateway", ""},
	// agentgateway.dev site: docs for routes, MCP and A2A proxying.
	{"git@github.com:agentgateway/website.git", "agentgateway/docs", ""},
	// kagent at the tag our generated API types come from (cluster runs an alpha17 dev build).
	{"git@github.com:kagent-dev/kagent.git", "kagent/kagent", "v1.0.0-alpha17"},
	// kagent.dev site: CRD and ScheduledRun docs. Written for 1.0.0, so check against the installed CRDs.
	{"git@github.com:kagent-dev/website.git", "kagent/docs", ""},
	// Agent Substrate at the version our go.mod replace points to.
	{"git@github.com:kagent-dev/substrate.git", "kagent/substrate", "v0.6.0-alpha3"},
	// kagent tool server: the kagent-tool-server MCP the agents can use.
	{"git@github.com:kagent-dev/tools.git", "kagent/tools", ""},
	// Argo CD: reference for GitOps delivery of deploy/.
	{"git@github.com:argoproj/argo-cd.git", "argocd/argocd", ""},
	// pi-go: harness and agents already in the cluster (pi-go, pigo-gh).
	{"git@github.com:dimetron/pi-go.git", "pi-dev/pi-go", ""},

	// --- Go dependencies, at the pinned versions (§3) ---

	// A2A protos (lf.a2a.v1) that internal/chat maps.
	{"git@github.com:a2aproject/a2a-go.git", "a2a/a2a-go", "v2.6.0"},
	// Wails v3: desktop app framework for cmd/pibot.
	{"git@github.com:wailsapp/wails.git", "wails/wails", "v3.1.0"},
	// ADK for Go (google.golang.org/adk/v2), pinned by policy for agent code.
	{"git@github.com:google/adk-go.git", "google/adk-go", "v2.7.1"},
	// goldmark: Markdown renderer for agent replies.
	{"git@github.com:yuin/goldmark.git", "goldmark/goldmark", "v1.8.7"},
}

func main() {
	for _, r := range repos {
		if err := sync(r, "tmp", run); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// sync clones r under root, or pulls an existing branch clone.
func sync(r repo, root string, git func(args ...string) error) error {
	dest := filepath.Join(root, r.dir)
	if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil {
		if r.tag != "" {
			fmt.Printf("keep  %s (%s)\n", dest, r.tag)
			return nil
		}
		fmt.Printf("pull  %s\n", dest)
		return git("-C", dest, "pull", "--ff-only", "--quiet")
	}
	fmt.Printf("clone %s %s\n", dest, r.tag)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	args := []string{"-c", "advice.detachedHead=false", "clone", "--quiet", "--depth", "1"}
	if r.tag != "" {
		args = append(args, "--branch", r.tag)
	}
	return git(append(args, r.url, dest)...)
}

func run(args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %v: %w", args, err)
	}
	return nil
}
