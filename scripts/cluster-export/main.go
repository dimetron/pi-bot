// cluster-export turns a full `kubectl get -o yaml` backup into clean
// manifests for the objects nothing else in git owns (spec 107, plan step 2).
//
//	go run ./scripts/cluster-export -in <backup dir> [-out .] [-write]
//
// The backup dir holds `namespaced/*.yaml` and `cluster/*.yaml` lists, as
// written on k3s to ~/k3s-backup-20261115. Secrets are never read. It
// skips objects a Helm release, a controller (ownerReferences), the
// Tailscale operator, kind or kubeadm made, and pi-bot's own objects,
// which are already in deploy/. Without -write it only prints the plan:
// which component each object goes to, and what was skipped and why.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type object = map[string]any

func main() {
	in := flag.String("in", "", "backup directory with namespaced/ and cluster/")
	out := flag.String("out", ".", "repository root to write into")
	write := flag.Bool("write", false, "write the files (default: print the plan only)")
	flag.Parse()
	if *in == "" {
		log.Fatal("-in is required")
	}
	objs, err := load(*in)
	if err != nil {
		log.Fatal(err)
	}
	plan := classify(objs)
	report(os.Stdout, plan)
	if *write {
		files, err := render(plan.kept)
		if err != nil {
			log.Fatal(err)
		}
		for _, name := range sortedKeys(files) {
			p := filepath.Join(*out, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				log.Fatal(err)
			}
			if err := os.WriteFile(p, files[name], 0o644); err != nil {
				log.Fatal(err)
			}
			fmt.Println("wrote", name)
		}
	}
}

// load reads every List in the backup, except anything holding Secrets.
func load(dir string) ([]object, error) {
	var all []object
	for _, sub := range []string{"namespaced", "cluster"} {
		paths, err := filepath.Glob(filepath.Join(dir, sub, "*.yaml"))
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			if strings.HasPrefix(filepath.Base(p), "secrets.") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			var list struct {
				Items []object `yaml:"items"`
			}
			if err := yaml.Unmarshal(b, &list); err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			all = append(all, list.Items...)
		}
	}
	if len(all) == 0 {
		return nil, errors.New("no objects found; is -in the backup directory?")
	}
	return all, nil
}

type kept struct {
	dest string // repo-relative directory
	obj  object
}

type plan struct {
	kept    []kept
	skipped map[string]int // reason -> count
}

// Kinds that are run-time state or always recreated by the cluster.
var stateKinds = set("Pod", "ReplicaSet", "ControllerRevision", "Endpoints", "EndpointSlice",
	"Event", "Lease", "PodMetrics", "NodeMetrics", "ServiceL2Status", "ConfigurationState",
	"Node", "CSINode", "PersistentVolume", "IPAddress", "ServiceCIDR", "APIService",
	"FlowSchema", "PriorityLevelConfiguration", "ClusterTrustBundle", "Secret", "Job")

// Namespaces left out: the cluster's own, kind's, and the ones the user
// dropped (agentshield, kubescape, 2026-11-15).
var skipNamespaces = set("kube-system", "kube-public", "kube-node-lease", "local-path-storage",
	"agentshield-system", "kubescape", "argocd", "default")

func classify(objs []object) plan {
	p := plan{skipped: map[string]int{}}
	for _, o := range objs {
		dest, reason := place(o)
		if reason != "" {
			p.skipped[reason]++
			continue
		}
		p.kept = append(p.kept, kept{dest, clean(o)})
	}
	return p
}

// place returns where an object goes, or why it is skipped.
func place(o object) (dest, skip string) {
	kind, _ := o["kind"].(string)
	md, _ := o["metadata"].(map[string]any)
	name, _ := md["name"].(string)
	ns, _ := md["namespace"].(string)
	labels := strMap(md["labels"])
	annots := strMap(md["annotations"])
	group := apiGroup(o)

	// metrics-server was installed by hand into kube-system, with its
	// APIService; both are otherwise skipped as built-in.
	if labels["k8s-app"] == "metrics-server" || strings.HasPrefix(name, "metrics-server") ||
		strings.Contains(name, "system:metrics-server") {
		if stateKinds[kind] && kind != "APIService" {
			return "", "run-time state: " + kind
		}
		return comp("metrics-server"), ""
	}

	switch {
	case stateKinds[kind]:
		return "", "run-time state: " + kind
	case len(anySlice(md["ownerReferences"])) > 0:
		return "", "owned by a controller"
	case annots["meta.helm.sh/release-name"] != "":
		return "", "Helm release " + annots["meta.helm.sh/release-name"]
	case kind == "Namespace" && skipNamespaces[name], skipNamespaces[ns]:
		return "", "namespace left out"
	case kind == "Namespace" && strings.HasPrefix(name, "kube-"):
		return "", "namespace left out"
	case name == "kube-root-ca.crt", name == "istio-ca-root-cert", name == "istio-ca-crl",
		kind == "ServiceAccount" && name == "default":
		return "", "created in every namespace"
	case kind == "ConfigMap" && (name == "istio-leader" || name == "istio-namespace-controller-election" ||
		name == "istio-ip-autoallocate"):
		return "", "istiod run-time state"
	case strings.HasPrefix(name, "local-path-provisioner"):
		return "", "kubernetes or kind built-in"
	case strings.HasPrefix(name, "system:"), strings.HasPrefix(name, "kubeadm:"),
		labels["kubernetes.io/bootstrapping"] != "", strings.HasPrefix(name, "kindnet"),
		kind == "StorageClass", kind == "PriorityClass" && strings.HasPrefix(name, "system-"):
		return "", "kubernetes or kind built-in"
	case labels["tailscale.com/managed"] == "true":
		return "", "made by the Tailscale operator"
	case labels["app.kubernetes.io/part-of"] == "pi-bot":
		return "", "pi-bot object, already in deploy/ or the roster"
	case kind == "Ingress" || kind == "ProxyGroup" || kind == "IPAddressPool" || kind == "L2Advertisement":
		return "", "slot-dependent, templated by components/slot"
	}

	// Components, by namespace first, then by API group and name.
	switch {
	case ns == "metallb-system" || group == "metallb.io" || strings.Contains(name, "metallb"):
		return comp("metallb"), ""
	case ns == "istio-system" || strings.HasSuffix(group, "istio.io") || strings.Contains(name, "istio"):
		return comp("istio"), ""
	case ns == "observability" || kind == "Namespace" && name == "observability":
		return comp("observability"), ""
	case ns == "tailscale" || group == "tailscale.com":
		return comp("tailscale-operator"), ""
	case ns == "ate-system" || ns == "podcertificate-controller-system" || group == "ate.dev":
		return comp("substrate"), ""
	case kind == "Namespace":
		return comp("namespaces"), ""
	case ns == "" && strings.HasPrefix(name, "prometheus"):
		return comp("prometheus"), ""
	case ns != "kagent":
		return "", "unassigned: " + kind + " " + ns + "/" + name
	}

	// kagent namespace.
	inst := labels["app.kubernetes.io/instance"]
	switch {
	case inst == "grafana" || strings.HasPrefix(name, "grafana"):
		return comp("grafana"), ""
	case inst == "prometheus" || strings.HasPrefix(name, "prometheus"):
		return comp("prometheus"), ""
	case strings.HasPrefix(name, "kagent-postgres"):
		return comp("kagent-postgresql"), ""
	case strings.HasPrefix(name, "mcp-desktop") || strings.HasPrefix(name, "agent-computer"):
		return "deploy/agent-computer", ""
	case group == "api.kagent.dev":
		return "deploy/cluster", ""
	}
	return "deploy/cluster/workloads", ""
}

func comp(name string) string { return "deploy/argocd/components/" + name + "/manifests" }

// Metadata fields the API server or controllers set, removed before commit.
// Finalizers go too: the controllers that need them add them again.
var serverFields = []string{"uid", "resourceVersion", "generation", "creationTimestamp",
	"managedFields", "selfLink", "deletionTimestamp", "deletionGracePeriodSeconds", "finalizers"}

func clean(o object) object {
	delete(o, "status")
	md, _ := o["metadata"].(map[string]any)
	for _, f := range serverFields {
		delete(md, f)
	}
	if a, ok := md["annotations"].(map[string]any); ok {
		for k := range a {
			if k == "kubectl.kubernetes.io/last-applied-configuration" ||
				k == "deployment.kubernetes.io/revision" ||
				strings.HasPrefix(k, "pv.kubernetes.io/") ||
				strings.HasPrefix(k, "volume.") {
				delete(a, k)
			}
		}
		if len(a) == 0 {
			delete(md, "annotations")
		}
	}
	spec, _ := o["spec"].(map[string]any)
	switch o["kind"] {
	case "Service":
		// Assigned by the cluster; a new cluster picks its own.
		for _, f := range []string{"clusterIP", "clusterIPs"} {
			delete(spec, f)
		}
	case "PersistentVolumeClaim":
		delete(spec, "volumeName")
	case "MutatingWebhookConfiguration", "ValidatingWebhookConfiguration":
		// istiod and metallb inject their per-cluster CA at run time.
		for _, w := range anySlice(o["webhooks"]) {
			if cc, ok := w.(map[string]any)["clientConfig"].(map[string]any); ok {
				delete(cc, "caBundle")
			}
		}
	case "CustomResourceDefinition":
		if conv, ok := spec["conversion"].(map[string]any); ok {
			if wh, ok := conv["webhook"].(map[string]any); ok {
				if cc, ok := wh["clientConfig"].(map[string]any); ok {
					delete(cc, "caBundle")
				}
			}
		}
	}
	return o
}

// render groups the kept objects into one multi-document file per
// destination and kind, sorted by namespace and name so reruns diff cleanly.
func render(ks []kept) (map[string][]byte, error) {
	groups := map[string][]object{}
	for _, k := range ks {
		kind, _ := k.obj["kind"].(string)
		file := filepath.ToSlash(filepath.Join(k.dest, strings.ToLower(kind)+".yaml"))
		groups[file] = append(groups[file], k.obj)
	}
	files := map[string][]byte{}
	for file, objs := range groups {
		sort.Slice(objs, func(i, j int) bool { return objKey(objs[i]) < objKey(objs[j]) })
		var b strings.Builder
		b.WriteString("# Exported from the live cluster by scripts/cluster-export (spec 107). Review before applying.\n")
		for _, o := range objs {
			y, err := marshal(o)
			if err != nil {
				return nil, err
			}
			b.WriteString("---\n")
			b.Write(y)
		}
		files[file] = []byte(b.String())
	}
	return files, nil
}

// marshal encodes like yaml.Marshal, except for multi-line strings that
// yaml.v3's literal block style doesn't keep intact when nested: a leading
// newline or space, or more than one trailing newline. Those are
// double-quoted instead; the rest stay literal blocks.
// The node tree is built by hand: yaml.Node.Encode emits text and parses
// it back, so the damage would already be done.
func marshal(o object) ([]byte, error) {
	return yaml.Marshal(toNode(o))
}

func toNode(v any) *yaml.Node {
	switch x := v.(type) {
	case map[string]any:
		n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, k := range sortedKeys(x) {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, toNode(x[k]))
		}
		return n
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, e := range x {
			n.Content = append(n.Content, toNode(e))
		}
		return n
	case string:
		if !strings.Contains(x, "\n") {
			break // single line: yaml.v3 quotes "true", "1" and the like itself
		}
		n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: x, Style: yaml.LiteralStyle}
		if strings.HasPrefix(x, "\n") || strings.HasPrefix(x, " ") || strings.HasSuffix(x, "\n\n") {
			n.Style = yaml.DoubleQuotedStyle
		}
		return n
	}
	// Numbers, booleans, null and one-line strings: yaml.v3 picks the tag and text.
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}
	}
	return &n
}

func report(w io.Writer, p plan) {
	byDest := map[string][]string{}
	for _, k := range p.kept {
		kind, _ := k.obj["kind"].(string)
		byDest[k.dest] = append(byDest[k.dest], kind+" "+objKey(k.obj))
	}
	for _, d := range sortedKeys(byDest) {
		sort.Strings(byDest[d])
		fmt.Fprintf(w, "%s (%d)\n", d, len(byDest[d]))
		for _, o := range byDest[d] {
			fmt.Fprintf(w, "  %s\n", o)
		}
	}
	fmt.Fprintln(w, "skipped:")
	for _, r := range sortedKeys(p.skipped) {
		fmt.Fprintf(w, "  %4d  %s\n", p.skipped[r], r)
	}
}

func objKey(o object) string {
	md, _ := o["metadata"].(map[string]any)
	ns, _ := md["namespace"].(string)
	name, _ := md["name"].(string)
	if ns == "" {
		return name
	}
	return ns + "/" + name
}

func apiGroup(o object) string {
	v, _ := o["apiVersion"].(string)
	if g, _, ok := strings.Cut(v, "/"); ok {
		return g
	}
	return ""
}

func strMap(v any) map[string]string {
	m := map[string]string{}
	if mm, ok := v.(map[string]any); ok {
		for k, x := range mm {
			s, _ := x.(string)
			m[k] = s
		}
	}
	return m
}

func anySlice(v any) []any { s, _ := v.([]any); return s }

func set(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
