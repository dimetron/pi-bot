package desktop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/dimetron/pi-bot/internal/browsercookies"
	"github.com/dimetron/pi-bot/internal/watch"
)

const chromePassword = "test-safe-storage"

type staticKey string

func (k staticKey) Key(context.Context) ([]byte, error) { return []byte(k), nil }

// chromeProfile writes a Chrome user data dir with one profile, "Default",
// whose Cookies DB (version 23: no host prefix) holds name=value per host.
func chromeProfile(t *testing.T, cookies map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Default"), 0o700)
	os.WriteFile(filepath.Join(dir, "Local State"), []byte(`{"profile":{"info_cache":{"Default":{"name":"Personal"}}}}`), 0o600)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "Default", "Cookies"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT)`,
		`INSERT INTO meta VALUES ('version', '23')`,
		`CREATE TABLE cookies(host_key TEXT, top_frame_site_key TEXT, name TEXT, value TEXT, encrypted_value BLOB, path TEXT,
			expires_utc INTEGER, is_secure INTEGER, is_httponly INTEGER, has_expires INTEGER, priority INTEGER, samesite INTEGER,
			source_scheme INTEGER, source_port INTEGER, has_cross_site_ancestor INTEGER)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	key, _ := pbkdf2.Key(sha1.New, chromePassword, []byte("saltysalt"), 1003, 16)
	block, _ := aes.NewCipher(key)
	for host, nv := range cookies {
		name, value, _ := strings.Cut(nv, "=")
		plain := []byte(value)
		pad := aes.BlockSize - len(plain)%aes.BlockSize
		plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
		enc := make([]byte, len(plain))
		cipher.NewCBCEncrypter(block, bytes.Repeat([]byte{' '}, aes.BlockSize)).CryptBlocks(enc, plain)
		if _, err := db.Exec(`INSERT INTO cookies VALUES (?,'',?,'',?,'/',0,1,1,0,1,1,2,443,0)`, host, name, append([]byte("v10"), enc...)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// fakeGateway is desktop-gw's /cookies API, keyed by cookie domain.
type fakeGateway struct {
	mu      sync.Mutex
	jar     map[string][]browsercookies.Cookie
	calls   []string
	noSigns bool // an old image without /cookies
}

func (g *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer s3cret" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, r.Method+" "+r.URL.RequestURI())
	if g.noSigns && strings.HasPrefix(r.URL.Path, "/cookies") {
		http.NotFound(w, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /computer/status":
		json.NewEncoder(w).Encode(ComputerStatus{State: "awake", SandboxID: "sb2"})
	case "POST /cookies":
		var body struct{ Cookies []browsercookies.Cookie }
		json.NewDecoder(r.Body).Decode(&body)
		for _, c := range body.Cookies {
			g.jar[c.Domain] = append(g.jar[c.Domain], c)
		}
		json.NewEncoder(w).Encode(map[string]any{"set": len(body.Cookies), "failed": []any{}})
	case "GET /cookies/domains":
		out := map[string]int{}
		for d, cs := range g.jar {
			out[d] = len(cs)
		}
		json.NewEncoder(w).Encode(out)
	case "DELETE /cookies":
		site, n := r.URL.Query().Get("domain"), 0
		for d, cs := range g.jar {
			if browsercookies.Site(d) == site {
				n += len(cs)
				delete(g.jar, d)
			}
		}
		json.NewEncoder(w).Encode(map[string]int{"deleted": n})
	default:
		http.NotFound(w, r)
	}
}

func signInService(t *testing.T, g *fakeGateway, cookies map[string]string) (*Service, chan string) {
	t.Helper()
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	events := make(chan string, 4)
	svc := New(&switchable{}, "https://k.ts.net", watch.New(nil, nil), func(name string, _ any) { events <- name })
	svc.ConfigureSettings(SettingsConfig{Path: filepath.Join(t.TempDir(), "settings.json"), Default: "https://k.ts.net"})
	svc.computerHTTP = srv.Client()
	svc.signInCfg = signInConfig{chromeDir: chromeProfile(t, cookies), keys: staticKey(chromePassword), now: time.Now}
	if _, err := svc.SaveAgentComputer(srv.URL, "s3cret"); err != nil {
		t.Fatal(err)
	}
	return svc, events
}

// noValues fails if any value the frontend receives contains a cookie value.
func noValues(t *testing.T, secrets []string, views ...any) {
	t.Helper()
	for _, v := range views {
		b, _ := json.Marshal(v)
		for _, s := range secrets {
			if bytes.Contains(b, []byte(s)) {
				t.Errorf("cookie value %q reached the UI in %s", s, b)
			}
		}
	}
}

func TestSignInsSync(t *testing.T) {
	g := &fakeGateway{jar: map[string][]browsercookies.Cookie{}}
	svc, _ := signInService(t, g, map[string]string{
		".github.com": "user_session=gh-secret", "mail.google.com": "SID=g-secret", "example.org": "x=other-secret",
	})
	secrets := []string{"gh-secret", "g-secret", "other-secret"}

	view := svc.SignIns()
	if !view.Supported || view.Profile != "Default" || len(view.Profiles) != 1 || view.Profiles[0].Name != "Personal" {
		t.Fatalf("SignIns = %+v", view)
	}
	sites, err := svc.SignInSites("Default")
	if err != nil || len(sites) != 3 {
		t.Fatalf("SignInSites = %+v, %v", sites, err)
	}
	if _, err := svc.SyncSignIns(); err == nil {
		t.Error("want an error with no sites ticked")
	}
	saved, err := svc.SaveSignIns("Default", []string{"github.com", ".mail.google.com", "gitlab.com"}, false)
	if err != nil || strings.Join(saved.Sites, ",") != "github.com,gitlab.com,google.com" {
		t.Fatalf("SaveSignIns = %+v, %v", saved, err)
	}
	res, err := svc.SyncSignIns()
	if err != nil {
		t.Fatal(err)
	}
	if res.Cookies != 2 || strings.Join(res.Sites, ",") != "github.com,google.com" ||
		len(res.Failed) != 1 || res.Failed[0].Site != "gitlab.com" {
		t.Errorf("SyncSignIns = %+v", res)
	}
	if gh := g.jar[".github.com"]; len(gh) != 1 || gh[0].Value != "gh-secret" || !gh[0].HTTPOnly || gh[0].SameSite != "Lax" {
		t.Errorf("gateway got %+v", g.jar)
	}
	if len(g.jar["example.org"]) != 0 {
		t.Error("an unticked site was synced")
	}
	have, err := svc.AgentComputerSignIns()
	if err != nil || len(have) != 2 || have[0].Site != "github.com" {
		t.Errorf("AgentComputerSignIns = %+v, %v", have, err)
	}
	sites, _ = svc.SignInSites("Default")
	if !sites[0].Ticked {
		t.Errorf("ticked sites should lead: %+v", sites)
	}
	noValues(t, secrets, view, sites, saved, res, have, svc.Settings())

	// Unticking google.com removes it from the agent computer.
	if _, err := svc.SaveSignIns("Default", []string{"github.com"}, false); err != nil {
		t.Fatal(err)
	}
	if len(g.jar[".github.com"]) != 1 || len(g.jar["mail.google.com"]) != 0 {
		t.Errorf("after untick: %v", g.jar)
	}
	rm, err := svc.RemoveSignIns()
	if err != nil || rm.Cookies != 1 || len(g.jar) != 0 {
		t.Errorf("RemoveSignIns = %+v, %v; jar %v", rm, err, g.jar)
	}
}

func TestSignInsOldGateway(t *testing.T) {
	g := &fakeGateway{jar: map[string][]browsercookies.Cookie{}, noSigns: true}
	svc, _ := signInService(t, g, map[string]string{"github.com": "s=v"})
	if _, err := svc.SaveSignIns("Default", []string{"github.com"}, false); err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"sync":   func() error { _, err := svc.SyncSignIns(); return err },
		"remove": func() error { _, err := svc.RemoveSignIns(); return err },
		"list":   func() error { _, err := svc.AgentComputerSignIns(); return err },
	} {
		if err := call(); !errors.Is(err, errNoSignIns) {
			t.Errorf("%s: err = %v, want errNoSignIns", name, err)
		}
	}
}

type countingKey struct{ n int }

func (k *countingKey) Key(context.Context) ([]byte, error) { k.n++; return []byte(chromePassword), nil }

func TestSignInsNoTokenNoKeychain(t *testing.T) {
	svc := New(&switchable{}, "https://k.ts.net", watch.New(nil, nil), func(string, any) {})
	svc.ConfigureSettings(SettingsConfig{Path: filepath.Join(t.TempDir(), "settings.json"), Default: "https://k.ts.net"})
	keys := &countingKey{}
	svc.signInCfg = signInConfig{chromeDir: chromeProfile(t, map[string]string{"github.com": "s=v"}), keys: keys, now: time.Now}
	if _, err := svc.SaveSignIns("Default", []string{"github.com"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SyncSignIns(); err == nil || keys.n != 0 {
		t.Errorf("err = %v, Keychain asked %d times", err, keys.n)
	}
}

func TestSignInsRejectsBadProfile(t *testing.T) {
	g := &fakeGateway{jar: map[string][]browsercookies.Cookie{}}
	svc, _ := signInService(t, g, nil)
	for _, p := range []string{"", "../x"} {
		if _, err := svc.SaveSignIns(p, []string{"a.com"}, false); err == nil {
			t.Errorf("SaveSignIns(%q) accepted", p)
		}
	}
}

func TestSignInsAutoSync(t *testing.T) {
	g := &fakeGateway{jar: map[string][]browsercookies.Cookie{}}
	svc, events := signInService(t, g, map[string]string{"github.com": "s=gh"})
	if _, err := svc.SaveSignIns("Default", []string{"github.com"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AgentComputerStatus(); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e != SignInsEvent {
			t.Fatalf("event %q", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no auto-sync")
	}
	g.mu.Lock()
	n := len(g.jar["github.com"])
	g.mu.Unlock()
	if n != 1 {
		t.Fatalf("jar = %v", g.jar)
	}
	// The same sandbox again: no second check.
	g.mu.Lock()
	before := len(g.calls)
	g.mu.Unlock()
	svc.AgentComputerStatus()
	time.Sleep(50 * time.Millisecond)
	g.mu.Lock()
	defer g.mu.Unlock()
	if extra := g.calls[before:]; len(extra) != 1 {
		t.Errorf("calls after the second status: %v", extra)
	}
}

func TestBatches(t *testing.T) {
	var cs []browsercookies.Cookie
	for range 2500 {
		cs = append(cs, browsercookies.Cookie{Name: "n", Value: "v"})
	}
	cs = append(cs, browsercookies.Cookie{Value: strings.Repeat("x", batchBytes)})
	got := batches(cs)
	total := 0
	for _, b := range got {
		total += len(b)
		if len(b) > batchCookies {
			t.Errorf("batch of %d", len(b))
		}
	}
	if total != len(cs) || len(got) != 4 {
		t.Errorf("%d batches, %d cookies", len(got), total)
	}
}
