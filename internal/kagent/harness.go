package kagent

import (
	"context"
	"regexp"
	"strings"

	apiv1 "github.com/kagent-dev/kagent/go/api/gen/kagent/api/v1"
)

// harnessMarks maps a word in a harness's runtime, image or name to the
// icon file under cmd/pibot/frontend/icons/harness (without .svg).
var harnessMarks = []struct {
	word *regexp.Regexp
	icon string
}{
	{regexp.MustCompile(`\bclaude\b`), "claude-code"},
	{regexp.MustCompile(`\bcodex\b`), "codex"},
	{regexp.MustCompile(`\bopencode\b`), "opencode"},
	{regexp.MustCompile(`\bopenclaw\b`), "openclaw"},
	{regexp.MustCompile(`\bhermes\b`), "hermes"},
	{regexp.MustCompile(`\bcursor\b`), "cursor"},
	{regexp.MustCompile(`\bpi(go)?\b`), "pi"}, // pi, pi-go, pigo
	{regexp.MustCompile(`\badk\b`), "adk"},
}

// managedRuntimes are kagent's own runtime adapters, named by the runtime
// field only: kagent compiles AgentTemplates for Google ADK.
var managedRuntimes = map[string]string{"kagent": "adk"}

// HarnessIcon picks the agent icon for a harness: from its runtime adapter
// (kagent = Google ADK, claude, codex, ...), then its BYO workload image,
// then its name. "" means
// no known product; the UI then shows the agent's letter avatar.
func HarnessIcon(runtime, image, name string) string {
	if icon, ok := managedRuntimes[strings.ToLower(runtime)]; ok {
		return icon
	}
	for _, s := range []string{runtime, imageName(image), name} {
		s = strings.ToLower(s)
		for _, m := range harnessMarks {
			if m.word.MatchString(s) {
				return m.icon
			}
		}
	}
	return ""
}

// imageName keeps the repository path of an image reference, without the
// registry host, tag or digest: "ghcr.io/dimetron/pi-go-kagent@sha256:…"
// becomes "dimetron/pi-go-kagent".
func imageName(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	if host, rest, ok := strings.Cut(ref, "/"); ok && strings.ContainsAny(host, ".:") {
		ref = rest
	}
	return ref
}

// harnessIcons returns the icon for every harness, by reference. The list
// is small and the API has no paging.
func (c *Client) harnessIcons(ctx context.Context) (map[Ref]string, error) {
	var out apiv1.ListHarnessesResponse
	if err := c.rpc().Unary(ctx, harnessSvc+"ListHarnesses", &apiv1.ListHarnessesRequest{}, &out); err != nil {
		return nil, err
	}
	icons := map[Ref]string{}
	for _, h := range out.GetHarnesses() {
		ref := refOf(h.GetRef())
		icons[ref] = HarnessIcon(h.GetRuntime(), h.GetWorkloadImage(), ref.Name)
	}
	return icons, nil
}

// modelNames returns the model each ModelConfig names (spec.model, e.g.
// "gpt-5.6-luna"), by reference. Like harnesses, the API has no paging.
func (c *Client) modelNames(ctx context.Context) (map[Ref]string, error) {
	var out apiv1.ListModelConfigsResponse
	if err := c.rpc().Unary(ctx, modelSvc+"ListModelConfigs", &apiv1.ListModelConfigsRequest{}, &out); err != nil {
		return nil, err
	}
	models := map[Ref]string{}
	for _, m := range out.GetModelConfigs() {
		models[refOf(m.GetRef())] = str(mapAt(m.GetResource().GetValue().AsMap(), "spec")["model"])
	}
	return models, nil
}
