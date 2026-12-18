// chart-export rebuilds a Helm chart from a release Secret, for charts that
// exist only as installed releases (spec 107 §5.2).
//
//	ssh k3s kubectl -n kagent get secret sh.helm.release.v1.kagent.v18 -o json |
//	  go run ./scripts/chart-export -out tmp/charts
//
// Helm keeps the chart's templates, files, values and metadata in the
// release, but not its subcharts: they are listed in Chart.yaml's
// dependencies and come back with `helm dependency build`. The release's
// user-supplied values (`config`) and rendered manifest are never written,
// since they can hold credentials. Only paths are printed.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// release is the part of Helm's release record this tool reads. Fields
// left out (config, manifest, info) are skipped on purpose.
type release struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	Chart   chart  `json:"chart"`
}

type chart struct {
	Metadata  map[string]any `json:"metadata"`
	Lock      map[string]any `json:"lock"`
	Templates []file         `json:"templates"`
	Files     []file         `json:"files"`
	Values    map[string]any `json:"values"`
	Schema    []byte         `json:"schema"` // base64 in JSON, decoded by encoding/json
}

type file struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

type secret struct {
	Type string            `json:"type"`
	Data map[string]string `json:"data"`
}

func main() {
	out := flag.String("out", "tmp/charts", "directory to write <chart>-<version>/ into")
	flag.Parse()
	dir, err := export(os.Stdin, *out)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(dir)
}

func export(r io.Reader, out string) (string, error) {
	rel, err := decode(r)
	if err != nil {
		return "", err
	}
	name, _ := rel.Chart.Metadata["name"].(string)
	version, _ := rel.Chart.Metadata["version"].(string)
	if name == "" || version == "" {
		return "", errors.New("release has no chart name or version")
	}
	dir := filepath.Join(out, name+"-"+version)
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	write := func(rel string, data []byte) error {
		p, err := within(dir, rel)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, data, 0o644)
	}
	deps := dependencyNames(rel.Chart.Metadata["dependencies"])
	meta, err := yaml.Marshal(rel.Chart.Metadata)
	if err != nil {
		return "", err
	}
	if err := write("Chart.yaml", meta); err != nil {
		return "", err
	}
	// Helm drops disabled subcharts from the stored Chart.yaml but not from
	// Chart.lock, and a lock that lists other charts makes `helm dependency
	// build` refuse. Without a lock it resolves the pinned versions anew.
	if len(rel.Chart.Lock) > 0 && dependencyNames(rel.Chart.Lock["dependencies"]) == deps {
		lock, err := yaml.Marshal(rel.Chart.Lock)
		if err != nil {
			return "", err
		}
		if err := write("Chart.lock", lock); err != nil {
			return "", err
		}
	}
	vals, err := yaml.Marshal(rel.Chart.Values)
	if err != nil {
		return "", err
	}
	if err := write("values.yaml", vals); err != nil {
		return "", err
	}
	if len(rel.Chart.Schema) > 0 {
		if err := write("values.schema.json", rel.Chart.Schema); err != nil {
			return "", err
		}
	}
	for _, f := range append(rel.Chart.Templates, rel.Chart.Files...) {
		if err := write(f.Name, f.Data); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// dependencyNames lists the dependency names in order. It also removes the
// run-time "enabled" flag Helm adds to each, which Chart.yaml doesn't carry.
func dependencyNames(v any) string {
	list, _ := v.([]any)
	names := make([]string, 0, len(list))
	for _, d := range list {
		if m, ok := d.(map[string]any); ok {
			delete(m, "enabled")
			name, _ := m["name"].(string)
			names = append(names, name)
		}
	}
	return strings.Join(names, ",")
}

// decode accepts the Secret as `kubectl get -o json` prints it. Its
// data.release is base64 (Kubernetes) of base64 (Helm) of gzip of JSON.
func decode(r io.Reader) (*release, error) {
	var s secret
	if err := json.NewDecoder(r).Decode(&s); err != nil {
		return nil, fmt.Errorf("reading the Secret: %w", err)
	}
	if s.Type != "helm.sh/release.v1" {
		return nil, fmt.Errorf("not a Helm release Secret (type %q)", s.Type)
	}
	b, err := base64.StdEncoding.DecodeString(s.Data["release"])
	if err != nil {
		return nil, fmt.Errorf("data.release: %w", err)
	}
	if b, err = base64.StdEncoding.DecodeString(string(b)); err != nil {
		return nil, fmt.Errorf("release payload: %w", err)
	}
	if bytes.HasPrefix(b, []byte{0x1f, 0x8b}) {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		if b, err = io.ReadAll(zr); err != nil {
			return nil, err
		}
	}
	var rel release
	if err := json.Unmarshal(b, &rel); err != nil {
		return nil, fmt.Errorf("release JSON: %w", err)
	}
	return &rel, nil
}

// within joins a chart-relative name to dir and refuses names that would
// land outside it.
func within(dir, name string) (string, error) {
	clean := path.Clean("/" + strings.ReplaceAll(name, "\\", "/"))
	if clean == "/" || strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
		return "", fmt.Errorf("unsafe file name %q in release", name)
	}
	return filepath.Join(dir, filepath.FromSlash(clean[1:])), nil
}
