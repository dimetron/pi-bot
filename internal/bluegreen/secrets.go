package bluegreen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// SecretRef names a Secret.
type SecretRef struct{ Namespace, Name string }

func (s SecretRef) String() string { return s.Namespace + "/" + s.Name }

// Secrets copied from one slot to the next (spec 107 §5.6). Substrate's
// identity and MITM CAs are left out on purpose: each cluster makes its own.
var Secrets = []SecretRef{
	{"kagent", "exa-mcp-token"},
	{"kagent", "github-mcp-proxy-gateway-token"},
	{"kagent", "github-mcp-token"},
	{"kagent", "kagent-ollama-cloud"},
	{"kagent", "linear-mcp-token"},
	{"kagent", "mcp-desktop-auth"},
	{"kagent", "tavily-mcp-token"},
	{"kagent", "kagent-postgres-owner"},
	{"kagent", "kagent-postgres-readwrite"},
	{"observability", "langfuse-otel"},
	{"tailscale", "operator-oauth"},
	{"ate-system", "substrate-postgres-owner"},
	{"ate-system", "substrate-postgres-readwrite"},
}

// CertSecrets are the Tailscale operator's TLS Secrets for the shared
// names. Copying them saves Let's Encrypt issuances (spec 107 §5.4a); a
// cluster that never takes the shared names (local) doesn't need them.
var CertSecrets = []SecretRef{
	{"tailscale", "kagent.example.ts.net"},
	{"tailscale", "kagent-api.example.ts.net"},
	{"tailscale", "agent-computer.example.ts.net"},
}

// CopySecrets copies each Secret's type and data from one target to
// another, creating the namespace if needed. Values stay in memory; log
// gets only names. Missing Secrets are reported together at the end.
func CopySecrets(ctx context.Context, k Kube, from, to Target, refs []SecretRef, log io.Writer) error {
	var missing []string
	namespaces := map[string]bool{}
	for _, ref := range refs {
		raw, err := k.Output(ctx, from, "-n", ref.Namespace, "get", "secret", ref.Name, "-o", "json", "--ignore-not-found")
		if err != nil {
			return fmt.Errorf("reading %s from %s: %w", ref, from, err)
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			missing = append(missing, ref.String())
			continue
		}
		out, err := portable(raw, ref)
		if err != nil {
			return err
		}
		if !namespaces[ref.Namespace] {
			if err := ensureNamespace(ctx, k, to, ref.Namespace); err != nil {
				return err
			}
			namespaces[ref.Namespace] = true
		}
		if err := k.Run(ctx, to, bytes.NewReader(out), io.Discard, "apply", "-f", "-"); err != nil {
			return fmt.Errorf("writing %s to %s: %w", ref, to, err)
		}
		fmt.Fprintf(log, "copied %s\n", ref)
	}
	if len(missing) > 0 {
		return fmt.Errorf("not found in %s: %s", from, strings.Join(missing, ", "))
	}
	return nil
}

// portable keeps only what a new cluster needs: name, namespace, type and
// data. Labels, owners and the server's fields are dropped.
func portable(raw []byte, ref SecretRef) ([]byte, error) {
	var s struct {
		Type string            `json:"type"`
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", ref, err)
	}
	return json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]string{"name": ref.Name, "namespace": ref.Namespace},
		"type":       s.Type,
		"data":       s.Data,
	})
}

func ensureNamespace(ctx context.Context, k Kube, t Target, ns string) error {
	raw, err := k.Output(ctx, t, "get", "namespace", ns, "-o", "name", "--ignore-not-found")
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		return nil
	}
	return k.Run(ctx, t, nil, io.Discard, "create", "namespace", ns)
}
