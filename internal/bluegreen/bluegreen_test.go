package bluegreen

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dimetron/pi-bot/internal/kagent"
)

// fake answers commands whose joined text contains a key, in order of
// the rules; it records every call with the stdin it was given.
type fake struct {
	mu    sync.Mutex
	rules []rule
	calls []string
	stdin map[string][]byte
}

type rule struct {
	match string
	out   string
	err   error
}

func (f *fake) Run(_ context.Context, stdin io.Reader, stdout io.Writer, name string, args ...string) error {
	line := name + " " + strings.Join(args, " ")
	var in []byte
	if stdin != nil {
		in, _ = io.ReadAll(stdin)
	}
	f.mu.Lock()
	f.calls = append(f.calls, line)
	if f.stdin == nil {
		f.stdin = map[string][]byte{}
	}
	f.stdin[line] = in
	f.mu.Unlock()
	for _, r := range f.rules {
		if strings.Contains(line, r.match) {
			io.WriteString(stdout, r.out)
			return r.err
		}
	}
	return nil
}

func (f *fake) called(sub string) []string {
	var got []string
	for _, c := range f.calls {
		if strings.Contains(c, sub) {
			got = append(got, c)
		}
	}
	return got
}

func TestParseTargetAndSSHQuoting(t *testing.T) {
	tg, err := ParseTarget("k3s:kind-kagent")
	if err != nil || tg.SSH != "k3s" || tg.Context != "kind-kagent" {
		t.Fatalf("ParseTarget = %+v, %v", tg, err)
	}
	name, args := tg.command("exec", "--", "sh", "-c", `psql -c "select 'x'"`)
	if name != "ssh" || args[0] != "k3s" {
		t.Fatalf("command = %s %v", name, args)
	}
	if want := `kubectl --context kind-kagent exec -- sh -c 'psql -c "select '\''x'\''"'`; args[1] != want {
		t.Errorf("remote command\n got %s\nwant %s", args[1], want)
	}
	if _, err := ParseTarget("k3s:"); err == nil {
		t.Error("want an error for a target without a context")
	}
}

const secretJSON = `{"apiVersion":"v1","kind":"Secret","type":"Opaque",
 "metadata":{"name":"kagent-ollama-cloud","namespace":"kagent","uid":"u","resourceVersion":"9","labels":{"x":"y"}},
 "data":{"OLLAMA_API_KEY":"c2stc2VjcmV0LXZhbHVl"}}`

func TestCopySecretsKeepsValuesOutOfLogs(t *testing.T) {
	f := &fake{rules: []rule{
		{match: "get secret kagent-ollama-cloud", out: secretJSON},
		{match: "get secret missing-one", out: ""},
		{match: "get namespace kagent", out: ""},
	}}
	var log bytes.Buffer
	from, to := Target{SSH: "k3s", Context: "kind-kagent"}, Target{Context: "kind-pibot-local"}
	err := CopySecrets(context.Background(), Kube{f}, from, to,
		[]SecretRef{{"kagent", "kagent-ollama-cloud"}, {"kagent", "missing-one"}}, &log)
	if err == nil || !strings.Contains(err.Error(), "kagent/missing-one") {
		t.Fatalf("err = %v, want the missing Secret named", err)
	}
	for _, s := range []string{log.String(), err.Error()} {
		if strings.Contains(s, "c2stc2VjcmV0LXZhbHVl") || strings.Contains(s, "sk-secret-value") {
			t.Fatalf("a Secret value reached the log or error: %q", s)
		}
	}
	if len(f.called("create namespace kagent")) != 1 {
		t.Errorf("namespace not created once: %v", f.calls)
	}
	applies := f.called("--context kind-pibot-local apply -f -")
	if len(applies) != 1 {
		t.Fatalf("applies = %v", applies)
	}
	in := string(f.stdin[applies[0]])
	if !strings.Contains(in, "c2stc2VjcmV0LXZhbHVl") || strings.Contains(in, "resourceVersion") || strings.Contains(in, `"x"`) {
		t.Errorf("applied Secret = %s, want only name, namespace, type and data", in)
	}
}

func TestMoveDBScalesBackAfterFailure(t *testing.T) {
	f := &fake{rules: []rule{
		{match: "containers[0].name", out: "postgresql"},
		{match: "from pg_database where not datistemplate", out: "kagent\n"},
		{match: "jsonpath={.spec.replicas}", out: "1"},
		{match: "pg_dump", out: "PGDMP..."},
		{match: "pg_restore", err: errors.New("exit 1")},
	}}
	var log bytes.Buffer
	from, to := Target{SSH: "k3s", Context: "kind-kagent"}, Target{SSH: "k3s", Context: "kind-kagent-green"}
	err := MoveDB(context.Background(), Kube{f}, from, to, &log)
	if err == nil || !strings.Contains(err.Error(), "restoring kagent") {
		t.Fatalf("err = %v", err)
	}
	for _, w := range Writers {
		if len(f.called("scale deployment "+w.Name+" --replicas=1")) != 1 {
			t.Errorf("%s not scaled back: %v", w, f.calls)
		}
	}
	for _, c := range f.called("scale deployment") {
		if strings.Contains(c, "kind-kagent ") {
			t.Errorf("source cluster was scaled: %s", c)
		}
	}
}

type fakeAPI struct{ list []kagent.Schedule }

func (a *fakeAPI) Schedules(context.Context) ([]kagent.Schedule, error) { return a.list, nil }
func (a *fakeAPI) SetPaused(_ context.Context, id string, p bool) (kagent.Schedule, error) {
	for i := range a.list {
		if a.list[i].ID == id {
			a.list[i].Paused = p
			return a.list[i], nil
		}
	}
	return kagent.Schedule{}, errors.New("no such id")
}

func TestScheduleCutoverResumesOnlyTheSavedSet(t *testing.T) {
	ref := kagent.Ref{Namespace: "kagent", Name: "chief-of-staff"}
	blue := &fakeAPI{list: []kagent.Schedule{
		{ID: "1", Agent: ref, Name: "morning", Paused: false},
		{ID: "2", Agent: ref, Name: "weekly", Paused: true},
	}}
	path := filepath.Join(t.TempDir(), "active.json")
	active, err := SaveActive(context.Background(), blue, path)
	if err != nil || len(active) != 1 {
		t.Fatalf("SaveActive = %v, %v", active, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode())
	}
	if err := PauseAll(context.Background(), blue, io.Discard); err != nil || !blue.list[0].Paused {
		t.Fatalf("PauseAll: %v, %+v", err, blue.list)
	}
	// Green got both, paused, through the database move.
	green := &fakeAPI{list: []kagent.Schedule{
		{ID: "a", Agent: ref, Name: "morning", Paused: true},
		{ID: "b", Agent: ref, Name: "weekly", Paused: true},
	}}
	if err := Resume(context.Background(), green, path, io.Discard); err != nil {
		t.Fatal(err)
	}
	if green.list[0].Paused || !green.list[1].Paused {
		t.Errorf("green = %+v, want only morning running", green.list)
	}
}

func TestAdvertising(t *testing.T) {
	f := &fake{rules: []rule{{match: "get ingress", out: `{"items":[
	 {"spec":{"tls":[{"hosts":["kagent"]}]},"status":{"loadBalancer":{"ingress":[{"hostname":"kagent.example.ts.net"}]}}},
	 {"spec":{"tls":[{"hosts":["kagent-api"]}]},"status":{}}]}`}}}
	got, err := Advertising(context.Background(), Kube{f}, Target{Context: "c"}, []string{"kagent", "kagent-api"})
	if err != nil || !got["kagent"] || got["kagent-api"] {
		t.Fatalf("Advertising = %v, %v", got, err)
	}
	err = WaitAdvertising(context.Background(), Kube{f}, Target{Context: "c"}, []string{"kagent-api"}, time.Millisecond, 20*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "kagent-api") {
		t.Fatalf("WaitAdvertising err = %v", err)
	}
}

func TestCheckMemory(t *testing.T) {
	free := "               total        used        free      shared  buff/cache   available\nMem:           15805       10512        1200        1100        5100         %s\n"
	for _, tc := range []struct {
		avail string
		ok    bool
	}{{"4100", true}, {"2500", false}} {
		f := &fake{rules: []rule{{match: "free -m", out: strings.Replace(free, "%s", tc.avail, 1)}}}
		_, err := CheckMemory(context.Background(), f, "k3s")
		if (err == nil) != tc.ok {
			t.Errorf("avail %s: err = %v", tc.avail, err)
		}
	}
}
