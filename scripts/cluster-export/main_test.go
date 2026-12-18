package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func obj(t *testing.T, s string) object {
	t.Helper()
	var o object
	if err := yaml.Unmarshal([]byte(s), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestPlace(t *testing.T) {
	for _, tc := range []struct{ yaml, dest, skip string }{
		{"kind: Pod\nmetadata: {name: p, namespace: kagent}", "", "run-time state: Pod"},
		{"kind: Deployment\nmetadata: {name: kagent-controller, namespace: kagent, annotations: {meta.helm.sh/release-name: kagent}}", "", "Helm release kagent"},
		{"kind: ConfigMap\nmetadata: {name: x, namespace: kagent, ownerReferences: [{kind: Agent}]}", "", "owned by a controller"},
		{"kind: Agent\napiVersion: api.kagent.dev/v1alpha3\nmetadata: {name: cfo, namespace: kagent, labels: {app.kubernetes.io/part-of: pi-bot}}", "", "pi-bot object, already in deploy/ or the roster"},
		{"kind: Deployment\nmetadata: {name: agentshield, namespace: agentshield-system}", "", "namespace left out"},
		{"kind: ConfigMap\nmetadata: {name: istio-ca-crl, namespace: tailscale}", "", "created in every namespace"},
		{"kind: StatefulSet\nmetadata: {name: kagent-ingress, namespace: tailscale, labels: {tailscale.com/managed: \"true\"}}", "", "made by the Tailscale operator"},
		{"kind: Agent\napiVersion: api.kagent.dev/v1alpha3\nmetadata: {name: pi-go, namespace: kagent}", "deploy/cluster", ""},
		{"kind: Deployment\nmetadata: {name: grafana, namespace: kagent, labels: {app.kubernetes.io/instance: grafana}}", comp("grafana"), ""},
		{"kind: ClusterRole\nmetadata: {name: prometheus}", comp("prometheus"), ""},
		{"kind: APIService\nmetadata: {name: v1beta1.metrics.k8s.io, labels: {k8s-app: metrics-server}}", comp("metrics-server"), ""},
		{"kind: PodMetrics\nmetadata: {name: metrics-server-abc, namespace: kube-system}", "", "run-time state: PodMetrics"},
		{"kind: Ingress\nmetadata: {name: kagent-ui, namespace: kagent}", "", "slot-dependent, templated by components/slot"},
		{"kind: ProxyGroup\napiVersion: tailscale.com/v1alpha1\nmetadata: {name: kagent-ingress}", "", "slot-dependent, templated by components/slot"},
		{"kind: Deployment\nmetadata: {name: mcp-desktop, namespace: kagent}", "deploy/agent-computer", ""},
	} {
		dest, skip := place(obj(t, tc.yaml))
		if dest != tc.dest || skip != tc.skip {
			t.Errorf("%s\n got (%q, %q), want (%q, %q)", tc.yaml, dest, skip, tc.dest, tc.skip)
		}
	}
}

func TestCleanStripsServerFields(t *testing.T) {
	o := clean(obj(t, `
kind: Service
metadata:
  name: s
  uid: u
  resourceVersion: "1"
  creationTimestamp: x
  managedFields: [{}]
  annotations:
    kubectl.kubernetes.io/last-applied-configuration: "{}"
spec:
  clusterIP: 10.96.0.1
  clusterIPs: [10.96.0.1]
  ports: [{port: 80}]
status: {loadBalancer: {}}
`))
	y, _ := yaml.Marshal(o)
	for _, gone := range []string{"uid", "resourceVersion", "creationTimestamp", "managedFields", "last-applied", "clusterIP", "status", "annotations"} {
		if strings.Contains(string(y), gone) {
			t.Errorf("%s left in:\n%s", gone, y)
		}
	}
	if !strings.Contains(string(y), "port: 80") {
		t.Errorf("spec lost:\n%s", y)
	}
}

func TestMarshalKeepsMultilineStrings(t *testing.T) {
	for _, s := range []string{
		"\napiVersion: v1\nkind: X\n",
		"line one\n\nline three\n",
		"trailing blanks\n\n\n",
		"  indented first\nsecond\n",
		"no newline at end\nsecond",
	} {
		b, err := marshal(object{"data": map[string]any{"k": s}})
		if err != nil {
			t.Fatal(err)
		}
		var back struct{ Data map[string]string }
		if err := yaml.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		if back.Data["k"] != s {
			t.Errorf("round trip of %q gave %q via\n%s", s, back.Data["k"], b)
		}
	}
	b, _ := marshal(object{"data": map[string]any{"probe": "true", "n": "1"}, "replicas": 2, "on": true})
	var back map[string]any
	yaml.Unmarshal(b, &back)
	data, _ := back["data"].(map[string]any)
	if data["probe"] != "true" || data["n"] != "1" || back["replicas"] != 2 || back["on"] != true {
		t.Errorf("scalar types not kept:\n%s", b)
	}
}

func TestLoadSkipsSecretsFile(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "namespaced"), 0o755)
	os.WriteFile(filepath.Join(dir, "namespaced", "secrets.yaml"), []byte("items:\n- kind: Secret\n  metadata: {name: s}\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "namespaced", "configmaps.yaml"), []byte("items:\n- kind: ConfigMap\n  metadata: {name: c}\n"), 0o600)
	objs, err := load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 1 || objs[0]["kind"] != "ConfigMap" {
		t.Fatalf("load = %v, want only the ConfigMap", objs)
	}
}
