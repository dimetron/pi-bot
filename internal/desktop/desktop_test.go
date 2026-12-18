package desktop

import (
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/sessionlog"
	"github.com/dimetron/pi-bot/internal/settings"
	"github.com/dimetron/pi-bot/internal/watch"
)

type fakeAPI struct {
	API
	created string
	sentTo  string
}

func (f *fakeAPI) CreateSession(_ context.Context, _ kagent.Ref, requestID, _ string) (string, error) {
	f.created = requestID
	return "sess-1", nil
}

func (f *fakeAPI) Send(_ context.Context, _ kagent.Ref, sessionID, _, _ string) iter.Seq2[chat.Event, error] {
	f.sentTo = sessionID
	return func(yield func(chat.Event, error) bool) {
		for _, ev := range []chat.Event{
			{Kind: chat.EventTask, TaskID: "t1"},
			{Kind: chat.EventDelta, PartID: "a", Text: "| a | b |\n|---|---|\n"},
			{Kind: chat.EventDelta, PartID: "a", Text: "| 1 | <script> |\n", Append: true},
			{Kind: chat.EventCompleted},
		} {
			if !yield(ev, nil) {
				return
			}
		}
	}
}

type recorder struct {
	mu   sync.Mutex
	ups  []ChatUpdate
	done chan struct{}
}

func (r *recorder) emit(name string, data any) {
	if name != ChatEvent {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	up := data.(ChatUpdate)
	r.ups = append(r.ups, up)
	if up.Done {
		close(r.done)
	}
}

func TestSendCreatesSessionAndStreamsRenderedUpdates(t *testing.T) {
	api := &fakeAPI{}
	rec := &recorder{done: make(chan struct{})}
	svc := New(api, "https://example", watch.New(nil, nil), rec.emit)

	turn, err := svc.Send("kagent", "cfo", "", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if turn.SessionID != "sess-1" || api.created != turn.MessageID {
		t.Fatalf("turn = %+v created = %q", turn, api.created)
	}
	select {
	case <-rec.done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not finish")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if api.sentTo != "sess-1" || len(rec.ups) != 4 {
		t.Fatalf("sentTo=%q ups=%d", api.sentTo, len(rec.ups))
	}
	html := rec.ups[2].HTML
	// Agent output is untrusted: raw HTML must never reach the webview.
	if !strings.Contains(html, "<table>") || strings.Contains(html, "<script>") {
		t.Fatalf("html = %s", html)
	}
}

func TestSendRejectsEmpty(t *testing.T) {
	svc := New(&fakeAPI{}, "", watch.New(nil, nil), func(string, any) {})
	if _, err := svc.Send("kagent", "cfo", "", ""); err == nil {
		t.Fatal("want error")
	}
}

func TestStabilizeHoldsBackMarkerOnlyLine(t *testing.T) {
	for in, want := range map[string]string{
		"Intro\n-":        "Intro\n",
		"Intro\n- item":   "Intro\n- item",
		"Title\n==":       "Title\n",
		"| a |\n|--":      "| a |\n",
		"Steps:\n2.":      "Steps:\n",
		"done\n":          "done\n",
		"no newline":      "no newline",
		"```go\nfmt.Prin": "```go\nfmt.Prin",
	} {
		if got := stabilize(in); got != want {
			t.Errorf("stabilize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPartStreamSkipsDuplicatesAndFinishesExact(t *testing.T) {
	p := newPartStream()
	steps := []struct {
		text   string
		append bool
		want   string
		ok     bool
	}{
		{"Intro", false, "Intro", true},
		{"\n-", true, "Intro\n", true},
		{" item", true, "Intro\n- item", true},
		{"Intro\n- item", false, "", false}, // final snapshot repeats the stream
		{"Intro\n- item", false, "", false}, // and the Task repeats it again
		{"\n---", true, "Intro\n- item\n", true},
	}
	for i, s := range steps {
		got, ok := p.add("a", s.text, s.append)
		if got != s.want || ok != s.ok {
			t.Fatalf("step %d: got %q,%t want %q,%t", i, got, ok, s.want, s.ok)
		}
	}
	if fin := p.finish(); fin["a"] != "Intro\n- item\n---" || len(fin) != 1 {
		t.Fatalf("finish = %q", fin)
	}
	if fin := p.finish(); len(fin) != 0 {
		t.Fatalf("second finish = %q", fin)
	}
}

type noSessions struct{ API }

func (noSessions) Sessions(context.Context, kagent.Ref) ([]kagent.Session, error) { return nil, nil }

// An agent with no conversations must reach the UI as [], not null.
func TestSessionsNeverNil(t *testing.T) {
	svc := New(noSessions{}, "", watch.New(nil, nil), func(string, any) {})
	got, err := svc.Sessions("kagent", "codex")
	if err != nil || got == nil {
		t.Fatalf("Sessions = %#v, %v; want empty non-nil", got, err)
	}
	b, _ := json.Marshal(got)
	if string(b) != "[]" {
		t.Fatalf("json = %s, want []", b)
	}
}

// The UI finds diagrams by goldmark's fenced-code class; keep that contract.
func TestMarkdownMarksMermaidBlocks(t *testing.T) {
	svc := New(&fakeAPI{}, "", watch.New(nil, nil), func(string, any) {})
	html := svc.Markdown("```mermaid\ngraph TD\n  A --> B\n```\n")
	if !strings.Contains(html, `<pre><code class="language-mermaid">`) || !strings.Contains(html, "A --&gt; B") {
		t.Fatalf("html = %s", html)
	}
}

type unnamedSessions struct {
	API
	calls int
}

func (u *unnamedSessions) Sessions(context.Context, kagent.Ref) ([]kagent.Session, error) {
	return []kagent.Session{{ID: "s1"}, {ID: "s2", Name: "Kept"}}, nil
}

func (u *unnamedSessions) History(_ context.Context, _ kagent.Ref, id string) ([]chat.Message, error) {
	u.calls++
	return []chat.Message{{Role: chat.RoleUser, Text: "Run 'uname -m' and 'ls /' in your workspace"}}, nil
}

// Unnamed chats are titled from their first message, like kagent's UI, once.
func TestSessionsTitleUnnamedChats(t *testing.T) {
	api := &unnamedSessions{}
	svc := New(api, "", watch.New(nil, nil), func(string, any) {})
	for range 2 {
		got, err := svc.Sessions("kagent", "claude")
		if err != nil || got[0].Name != "Run 'uname -m' and '..." || got[1].Name != "Kept" {
			t.Fatalf("sessions = %+v, %v", got, err)
		}
	}
	if api.calls != 1 {
		t.Fatalf("history fetched %d times, want 1 (cached)", api.calls)
	}
}

type switchable struct {
	API
	url  string
	rt   http.RoundTripper
	user string
}

func (s *switchable) SetEndpoint(u string, rt http.RoundTripper) { s.url, s.rt = u, rt }
func (s *switchable) User(context.Context) (string, error)       { return s.user, nil }

func TestAgentComputerSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	svc := New(&switchable{}, "https://k.ts.net", watch.New(nil, nil), func(string, any) {})
	svc.ConfigureSettings(SettingsConfig{Path: path, Source: "default", Default: "https://k.ts.net", Dial: func(string, http.RoundTripper) API { return &switchable{} }})
	if _, err := AgentComputerLink(svc); err == nil {
		t.Fatal("want an error before a token is saved")
	}
	view, err := svc.SaveAgentComputer("", "Bearer s3cret")
	if err != nil || !view.AgentComputerTokenSet || view.AgentComputerURL != settings.DefaultAgentComputerURL {
		t.Fatalf("view = %+v, %v", view, err)
	}
	if link, _ := AgentComputerLink(svc); link != settings.DefaultAgentComputerURL+"/#token=s3cret" {
		t.Fatalf("link = %q", link)
	}
	// A URL change with an empty token keeps the token, and the endpoint
	// setting doesn't wipe either.
	if _, err := svc.SaveAgentComputer("https://desk.example.ts.net/", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveProfile(ProfileInput{Name: "Other", KagentURL: "https://other.ts.net"}); err != nil {
		t.Fatal(err)
	}
	if link, _ := AgentComputerLink(svc); link != "https://desk.example.ts.net/#token=s3cret" {
		t.Fatalf("link after other saves = %q", link)
	}
	if b, _ := json.Marshal(svc.Settings()); strings.Contains(string(b), "s3cret") {
		t.Fatalf("Settings() leaks the token: %s", b)
	}
}

func TestAgentComputerStatusWakeSleep(t *testing.T) {
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		got = append(got, r.Method+" "+r.URL.Path)
		state := map[string]string{"/computer/status": "asleep", "/computer/wake": "awake", "/computer/sleep": "asleep"}[r.URL.Path]
		if state == "" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(ComputerStatus{State: state, SandboxID: "sb1"})
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "settings.json")
	svc := New(&switchable{}, "https://k.ts.net", watch.New(nil, nil), func(string, any) {})
	svc.ConfigureSettings(SettingsConfig{Path: path, Default: "https://k.ts.net"})
	svc.computerHTTP = srv.Client()
	if _, err := svc.AgentComputerStatus(); err == nil {
		t.Fatal("want an error before a token is saved")
	}
	if _, err := svc.SaveAgentComputer(srv.URL, "s3cret"); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		call func() (ComputerStatus, error)
		want string
	}{{svc.AgentComputerStatus, "asleep"}, {svc.WakeAgentComputer, "awake"}, {svc.SleepAgentComputer, "asleep"}} {
		st, err := step.call()
		if err != nil || st.State != step.want {
			t.Fatalf("got %+v, %v; want %s", st, err, step.want)
		}
	}
	if want := "GET /computer/status,POST /computer/wake,POST /computer/sleep"; strings.Join(got, ",") != want {
		t.Fatalf("requests = %v", got)
	}
}

type avatarAPI struct {
	API
	ref    kagent.Ref
	avatar string
}

func (f *avatarAPI) SetAvatar(_ context.Context, ref kagent.Ref, avatar string) error {
	f.ref, f.avatar = ref, avatar
	return nil
}

func TestSetAvatarValidatesStoresAndRefreshes(t *testing.T) {
	api := &avatarAPI{}
	var events []string
	svc := New(api, "", watch.New(nil, nil), func(name string, _ any) { events = append(events, name) })
	if err := svc.SetAvatar("kagent", "cfo", "circle/cyan"); err == nil || api.avatar != "" {
		t.Fatalf("unknown avatar accepted: err=%v stored=%q", err, api.avatar)
	}
	if err := svc.SetAvatar("kagent", "cfo", "flower/orange"); err != nil {
		t.Fatal(err)
	}
	if api.ref != (kagent.Ref{Namespace: "kagent", Name: "cfo"}) || api.avatar != "flower/orange" {
		t.Fatalf("stored %v %q", api.ref, api.avatar)
	}
	if len(events) != 1 || events[0] != AgentsEvent {
		t.Fatalf("events = %v", events)
	}
	if err := svc.SetAvatar("kagent", "cfo", ""); err != nil || api.avatar != "" {
		t.Fatalf("reset: err=%v stored=%q", err, api.avatar)
	}
	if o := svc.AvatarOptions(); len(o.Shapes) != 10 || len(o.Colours) != 8 {
		t.Fatalf("options = %+v", o)
	}
}

func TestAgentComputerTicket(t *testing.T) {
	var auth string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/ticket" {
			http.NotFound(w, r)
			return
		}
		auth = r.Header.Get("Authorization")
		if auth != "Bearer s3cret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"ticket":"t-1","control":true}`))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "settings.json")
	svc := New(&switchable{}, "https://k.ts.net", watch.New(nil, nil), func(string, any) {})
	svc.ConfigureSettings(SettingsConfig{Path: path, Default: "https://k.ts.net"})
	svc.computerHTTP = srv.Client()
	if _, err := svc.AgentComputerTicket(); err == nil || !strings.Contains(err.Error(), "no agent computer token") {
		t.Fatalf("want the no-token error, got %v", err)
	}
	if _, err := svc.SaveAgentComputer(srv.URL, "s3cret"); err != nil {
		t.Fatal(err)
	}
	tk, err := svc.AgentComputerTicket()
	if err != nil {
		t.Fatal(err)
	}
	if want := "wss://" + strings.TrimPrefix(srv.URL, "https://") + "/ws/screen"; tk.WSURL != want || tk.Ticket != "t-1" || !tk.Control {
		t.Fatalf("ticket = %+v, want ws %s", tk, want)
	}
	if b, _ := json.Marshal(tk); strings.Contains(string(b), "s3cret") {
		t.Fatal("the token must not reach the webview")
	}
	if _, err := svc.SaveAgentComputer(srv.URL, "wrong"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AgentComputerTicket(); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want a 401 error, got %v", err)
	}
}

func TestAgentComputerShellTicket(t *testing.T) {
	reply := `{"ticket":"sh-1","control":true,"scope":"shell"}`
	status := http.StatusOK
	var query string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if status != http.StatusOK {
			http.Error(w, "the shell is turned off", status)
			return
		}
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()
	svc := New(&switchable{}, "https://k.ts.net", watch.New(nil, nil), func(string, any) {})
	svc.ConfigureSettings(SettingsConfig{Path: filepath.Join(t.TempDir(), "settings.json"), Default: "https://k.ts.net"})
	svc.computerHTTP = srv.Client()
	if _, err := svc.SaveAgentComputer(srv.URL, "s3cret"); err != nil {
		t.Fatal(err)
	}
	tk, err := svc.AgentComputerShellTicket()
	if err != nil {
		t.Fatal(err)
	}
	if want := "wss://" + strings.TrimPrefix(srv.URL, "https://") + "/ws/shell"; tk.WSURL != want || tk.Ticket != "sh-1" || query != "scope=shell" {
		t.Fatalf("ticket = %+v (query %q), want ws %s", tk, query, want)
	}
	// A gateway without the shell ignores the scope and returns a screen ticket.
	reply = `{"ticket":"t-1","control":true}`
	if _, err := svc.AgentComputerShellTicket(); err == nil || !strings.Contains(err.Error(), "no shell yet") {
		t.Fatalf("want the no-shell error, got %v", err)
	}
	status = http.StatusForbidden
	if _, err := svc.AgentComputerShellTicket(); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("want the turned-off error, got %v", err)
	}
	// Screen tickets are unchanged and carry no scope.
	status = http.StatusOK
	if tk, err := svc.AgentComputerTicket(); err != nil || !strings.HasSuffix(tk.WSURL, "/ws/screen") || query != "" {
		t.Fatalf("screen ticket = %+v, %v (query %q)", tk, err, query)
	}
}

type respondAPI struct {
	fakeAPI
	task string
	resp chat.Response
}

func (f *respondAPI) Respond(_ context.Context, _ kagent.Ref, _, taskID, _ string, r chat.Response) iter.Seq2[chat.Event, error] {
	f.task, f.resp = taskID, r
	return func(yield func(chat.Event, error) bool) {
		if yield(chat.Event{Kind: chat.EventDelta, PartID: "a", Text: "Deleted."}, nil) {
			yield(chat.Event{Kind: chat.EventCompleted}, nil)
		}
	}
}

func TestRespondStreamsResumedTurn(t *testing.T) {
	api := &respondAPI{}
	rec := &recorder{done: make(chan struct{})}
	svc := New(api, "https://example", watch.New(nil, nil), rec.emit)
	r := chat.Response{Kind: chat.PauseApproval, Approvals: []chat.Approval{{ID: "d1", Approved: true}}}
	if _, err := svc.Respond("kagent", "cfo", "sess-1", "t1", r); err != nil {
		t.Fatal(err)
	}
	select {
	case <-rec.done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not finish")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if api.task != "t1" || api.resp.Approvals[0].ID != "d1" || len(rec.ups) < 2 || !strings.Contains(rec.ups[0].HTML, "Deleted.") {
		t.Fatalf("task=%q ups=%+v", api.task, rec.ups)
	}
	for _, bad := range []struct{ session, task string }{{"", "t1"}, {"sess-1", ""}} {
		if _, err := svc.Respond("kagent", "cfo", bad.session, bad.task, r); err == nil {
			t.Errorf("Respond(%q, %q): no error", bad.session, bad.task)
		}
	}
	if _, err := svc.Respond("kagent", "cfo", "sess-1", "t1", chat.Response{Kind: chat.PauseApproval}); err == nil {
		t.Error("empty approval accepted")
	}
}

func TestTurnIsWrittenToSessionLog(t *testing.T) {
	root := t.TempDir()
	rec := &recorder{done: make(chan struct{})}
	svc := New(&respondAPI{}, "https://example", watch.New(nil, nil), rec.emit)
	SetSessionLog(svc, sessionlog.New(root))
	r := chat.Response{Kind: chat.PauseApproval, Approvals: []chat.Approval{{ID: "d1", Approved: true}}}
	if _, err := svc.Respond("kagent", "cfo", "sess-1", "t1", r); err != nil {
		t.Fatal(err)
	}
	select {
	case <-rec.done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not finish")
	}
	b, err := os.ReadFile(filepath.Join(root, "sess-1", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r sessionlog.Record
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		types = append(types, r.Type)
		if r.Type == sessionlog.TypeRespond && (r.TaskID != "t1" || r.Response.Approvals[0].ID != "d1") {
			t.Errorf("respond record = %+v", r)
		}
	}
	if got := strings.Join(types, ","); got != "respond,event,event" {
		t.Fatalf("types = %s", got)
	}
	if meta, _ := os.ReadFile(filepath.Join(root, "sess-1", "meta.json")); !strings.Contains(string(meta), `"agent": "kagent/cfo"`) {
		t.Fatalf("meta = %s", meta)
	}
}
