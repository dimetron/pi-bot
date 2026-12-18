package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, rel map[string]any) *bytes.Buffer {
	t.Helper()
	raw, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(raw)
	zw.Close()
	helm := base64.StdEncoding.EncodeToString(gz.Bytes())
	sec := map[string]any{
		"type": "helm.sh/release.v1",
		"data": map[string]string{"release": base64.StdEncoding.EncodeToString([]byte(helm))},
	}
	var buf bytes.Buffer
	json.NewEncoder(&buf).Encode(sec)
	return &buf
}

func TestExportWritesChartButNotConfig(t *testing.T) {
	in := fixture(t, map[string]any{
		"name":     "kagent",
		"version":  18,
		"config":   map[string]any{"apiKey": "sk-secret-value"},
		"manifest": "kind: Secret\ndata:\n  token: c2VjcmV0\n",
		"chart": map[string]any{
			"metadata": map[string]any{"name": "kagent", "version": "v1.0.0-test", "apiVersion": "v2",
				"dependencies": []any{map[string]any{"name": "kagent-tools", "version": "0.3.0"}}},
			"templates": []any{map[string]any{"name": "templates/deploy.yaml", "data": []byte("kind: Deployment\n")}},
			"files":     []any{map[string]any{"name": "crds/agents.yaml", "data": []byte("kind: CustomResourceDefinition\n")}},
			"values":    map[string]any{"replicas": 1},
			"schema":    []byte(`{"type":"object"}`),
		},
	})
	out := t.TempDir()
	dir, err := export(in, out)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(out, "kagent-v1.0.0-test"); dir != want {
		t.Fatalf("dir = %s, want %s", dir, want)
	}
	for name, want := range map[string]string{
		"Chart.yaml":            "kagent-tools",
		"values.yaml":           "replicas: 1",
		"values.schema.json":    `"object"`,
		"templates/deploy.yaml": "Deployment",
		"crds/agents.yaml":      "CustomResourceDefinition",
	} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s = %q, want it to contain %q", name, b, want)
		}
	}
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if info != nil && !info.IsDir() {
			b, _ := os.ReadFile(p)
			if bytes.Contains(b, []byte("sk-secret-value")) || bytes.Contains(b, []byte("c2VjcmV0")) {
				t.Errorf("%s holds the release's config or manifest", p)
			}
		}
		return nil
	})
}

func TestExportDropsLockForPrunedSubcharts(t *testing.T) {
	in := fixture(t, map[string]any{"chart": map[string]any{
		"metadata": map[string]any{"name": "x", "version": "1", "dependencies": []any{
			map[string]any{"name": "tools", "version": "0.3.0", "enabled": true}}},
		"lock": map[string]any{"dependencies": []any{
			map[string]any{"name": "tools"}, map[string]any{"name": "oauth2-proxy"}}},
	}})
	dir, err := export(in, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Chart.lock")); !os.IsNotExist(err) {
		t.Errorf("Chart.lock written for a lock that lists a pruned subchart (stat err %v)", err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "Chart.yaml"))
	if strings.Contains(string(b), "enabled") {
		t.Errorf("Chart.yaml keeps Helm's run-time enabled flag:\n%s", b)
	}
}

func TestExportRefusesUnsafeNames(t *testing.T) {
	in := fixture(t, map[string]any{"chart": map[string]any{
		"metadata":  map[string]any{"name": "x", "version": "1"},
		"templates": []any{map[string]any{"name": "../../etc/evil", "data": []byte("x")}},
	}})
	if _, err := export(in, t.TempDir()); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("err = %v, want an unsafe-name error", err)
	}
}

func TestExportRejectsOtherSecrets(t *testing.T) {
	in := strings.NewReader(`{"type":"Opaque","data":{"release":""}}`)
	if _, err := export(in, t.TempDir()); err == nil {
		t.Fatal("want an error for a non-Helm Secret")
	}
}
