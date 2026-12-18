package desktop

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/settings"
	"github.com/dimetron/pi-bot/internal/sshproxy"
	"github.com/dimetron/pi-bot/internal/watch"
)

func profileService(t *testing.T) (*Service, *switchable, *[]string, string) {
	t.Helper()
	api := &switchable{url: "https://default.ts.net"}
	var events []string
	svc := New(api, "https://default.ts.net", watch.New(nil, nil), func(name string, _ any) { events = append(events, name) })
	path := filepath.Join(t.TempDir(), "settings.json")
	svc.ConfigureSettings(SettingsConfig{Path: path, Source: "default", Default: "https://default.ts.net",
		Dial: func(string, http.RoundTripper) API { return &switchable{user: "admin@kagent.dev"} }})
	return svc, api, &events, path
}

func TestProfilesAddUseRemove(t *testing.T) {
	svc, api, events, path := profileService(t)

	v, err := svc.Profiles()
	if err != nil || len(v.Profiles) != 1 || !v.Profiles[0].BuiltIn || v.Active != settings.DefaultProfile || v.InUse != settings.DefaultProfile {
		t.Fatalf("initial = %+v, %v", v, err)
	}

	v, err = svc.SaveProfile(ProfileInput{Name: " Green ", KagentURL: "https://green.ts.net/", ProxyMode: "custom", ProxyURL: "socks5://me:s3cret@127.0.0.1:1080"})
	if err != nil || len(v.Profiles) != 2 {
		t.Fatalf("add = %+v, %v", v, err)
	}
	green := v.Profiles[1]
	if green.Name != "Green" || green.KagentURL != "https://green.ts.net" || green.ProxyURL != "socks5://me@127.0.0.1:1080" || !green.ProxyPasswordSet {
		t.Fatalf("green = %+v", green)
	}
	if api.url != "https://default.ts.net" || len(*events) != 0 {
		t.Fatal("adding a profile must not switch")
	}
	if b, _ := json.Marshal(v); strings.Contains(string(b), "s3cret") {
		t.Fatalf("view leaks the proxy password: %s", b)
	}
	for _, bad := range []ProfileInput{
		{Name: "green", KagentURL: "https://x.ts.net"},   // duplicate name
		{Name: "Default", KagentURL: "https://x.ts.net"}, // reserved
		{Name: "", KagentURL: "https://x.ts.net"},
		{Name: "X", KagentURL: "x.ts.net"},
		{Name: "X", KagentURL: "https://x.ts.net", ProxyMode: "custom", ProxyURL: "ftp://h:1"},
	} {
		if _, err := svc.SaveProfile(bad); err == nil {
			t.Errorf("SaveProfile(%+v): want error", bad)
		}
	}

	svc.substrate = &SubstrateView{} // cached from the old server
	v, err = svc.UseProfile(green.ID)
	if err != nil || v.Active != green.ID || v.InUse != green.ID || api.url != "https://green.ts.net" || api.rt == nil {
		t.Fatalf("use = %+v, %v, api %s", v, err, api.url)
	}
	if (*events)[len(*events)-1] != SettingsEvent {
		t.Fatalf("events = %v", *events)
	}
	if svc.substrate != nil {
		t.Fatal("a switch must drop the dashboards cache of the old server")
	}
	if st := svc.Status(); st.Profile != "Green" || st.Proxy != "127.0.0.1:1080" || st.Source != "profile" {
		t.Fatalf("status = %+v", st)
	}

	// Editing with the user but no password keeps the saved password, and
	// editing the profile in use switches to the new URL.
	if _, err := svc.SaveProfile(ProfileInput{ID: green.ID, Name: "Green", KagentURL: "https://green2.ts.net", ProxyMode: "custom", ProxyURL: "socks5://me@127.0.0.1:1080"}); err != nil {
		t.Fatal(err)
	}
	saved, _ := settings.Load(path)
	if p, _ := saved.Profile(green.ID); p.Proxy.URL != "socks5://me:s3cret@127.0.0.1:1080" || api.url != "https://green2.ts.net" {
		t.Fatalf("after edit: %+v, api %s", p, api.url)
	}

	if _, err := svc.RemoveProfile(settings.DefaultProfile); err == nil {
		t.Fatal("Default must not be removable")
	}
	v, err = svc.RemoveProfile(green.ID)
	if err != nil || len(v.Profiles) != 1 || v.Active != settings.DefaultProfile || api.url != "https://default.ts.net" {
		t.Fatalf("remove = %+v, %v, api %s", v, err, api.url)
	}
	if st := svc.Status(); st.Profile != DefaultProfileName || st.Source != "default" {
		t.Fatalf("status = %+v", st)
	}
}

func TestDefaultProfileProxyOnly(t *testing.T) {
	svc, api, _, path := profileService(t)
	v, err := svc.SaveProfile(ProfileInput{ID: settings.DefaultProfile, Name: "ignored", KagentURL: "https://ignored", ProxyMode: "none"})
	if err != nil || v.Profiles[0].Name != DefaultProfileName || v.Profiles[0].KagentURL != "https://default.ts.net" || v.Profiles[0].ProxyMode != "none" {
		t.Fatalf("default = %+v, %v", v, err)
	}
	if saved, _ := settings.Load(path); saved.DefaultProxy.Mode != "none" || len(saved.Profiles) != 0 {
		t.Fatalf("file = %+v", saved)
	}
	if api.rt == nil {
		t.Fatal("saving the profile in use applies its proxy")
	}
}

func TestFlagSourceSwitchesOnUse(t *testing.T) {
	svc, api, _, _ := profileService(t)
	svc.ConfigureSettings(SettingsConfig{Path: svc.settings.Path, Source: "flag", Default: "https://default.ts.net"})
	v, _ := svc.SaveProfile(ProfileInput{Name: "Tunnel", KagentURL: "http://127.0.0.1:18083", ProxyMode: "none"})
	if v.InUse != "" || api.url != "https://default.ts.net" {
		t.Fatalf("with -url nothing is in use: %+v", v)
	}
	if st := svc.Status(); st.Profile != "" || st.Source != "flag" {
		t.Fatalf("status = %+v", st)
	}
	v, err := svc.UseProfile(v.Profiles[1].ID)
	if err != nil || v.Source != "profile" || api.url != "http://127.0.0.1:18083" {
		t.Fatalf("use = %+v, %v", v, err)
	}
}

// TestTransportThroughProxy sends a real kagent call through an HTTP proxy.
func TestTransportThroughProxy(t *testing.T) {
	kagentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusTeapot)
	}))
	defer kagentSrv.Close()
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		if r.URL.Host == "" { // not a proxy request
			http.Error(w, "not proxied", http.StatusBadRequest)
			return
		}
		http.Error(w, "from proxy", http.StatusBadGateway)
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)

	rt, err := Transport(settings.Proxy{Mode: settings.ProxyCustom, URL: "http://" + pu.Host}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := kagent.New(kagentSrv.URL, "")
	c.SetEndpoint(kagentSrv.URL, rt)
	if _, err := c.User(t.Context()); err == nil || proxied.Load() == 0 {
		t.Fatalf("custom proxy: err %v, proxied %d", err, proxied.Load())
	}

	// Mode none never consults the environment. (Go caches HTTP_PROXY on
	// first use and skips loopback, so check the transport, not a request.)
	rt, _ = Transport(settings.Proxy{Mode: settings.ProxyNone}, nil)
	if rt.(*http.Transport).Proxy != nil {
		t.Fatal("mode none has a proxy func")
	}
	if rt, _ := Transport(settings.Proxy{}, nil); rt == nil || rt.(*http.Transport).Proxy != nil {
		t.Fatal("an empty mode is none: a direct transport")
	}
	if rt, _ := Transport(settings.Proxy{Mode: settings.ProxySystem}, nil); rt != nil {
		t.Fatal("mode system is Go's default transport")
	}
}

// TestHelperSSH is a fake ssh for TestSSHProfile: it only listens on the -D
// port, which is all Manager.Start waits for.
func TestHelperSSH(t *testing.T) {
	if os.Getenv("PIBOT_FAKE_SSH") == "" {
		return
	}
	for i, a := range os.Args {
		if a == "-D" {
			l, err := net.Listen("tcp", os.Args[i+1])
			if err != nil {
				os.Exit(255)
			}
			for {
				c, err := l.Accept()
				if err != nil {
					os.Exit(0)
				}
				c.Close()
			}
		}
	}
	os.Exit(255)
}

func TestSSHProfile(t *testing.T) {
	svc, api, _, _ := profileService(t)
	ssh := sshproxy.NewCommand(func(args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=TestHelperSSH", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "PIBOT_FAKE_SSH=1")
		return cmd
	})
	t.Cleanup(ssh.Close)
	svc.settings.SSH = ssh

	v, err := svc.SaveProfile(ProfileInput{Name: "k3s", KagentURL: "https://kagent.ts.net", ProxyMode: "ssh", ProxyURL: "k3s"})
	if err != nil || v.Profiles[1].ProxyMode != "ssh" || v.Profiles[1].ProxyURL != "ssh://k3s" {
		t.Fatalf("save = %+v, %v", v, err)
	}
	if _, err := svc.UseProfile(v.Profiles[1].ID); err != nil || api.rt == nil {
		t.Fatalf("use: %v", err)
	}
	if st := svc.Status(); st.Proxy != "ssh k3s" {
		t.Fatalf("status = %+v", st)
	}
	d, _ := settings.ParseSSH("k3s")
	if err := ssh.Start(d); err != nil || !ssh.Running(d) {
		t.Fatalf("tunnel: %v", err)
	}
	if _, err := svc.UseProfile(settings.DefaultProfile); err != nil {
		t.Fatal(err)
	}
	if ssh.Running(d) {
		t.Fatal("switching away must stop the tunnel")
	}
	// Testing a profile that isn't in use leaves no tunnel behind.
	svc.TestProfile(ProfileInput{ID: v.Profiles[1].ID, Name: "k3s", KagentURL: "https://kagent.ts.net", ProxyMode: "ssh", ProxyURL: "k3s"})
	if ssh.Running(d) {
		t.Fatal("a test must not leave the tunnel running")
	}
	if _, err := svc.SaveProfile(ProfileInput{Name: "bad", KagentURL: "https://x.ts.net", ProxyMode: "ssh", ProxyURL: "-oProxyCommand=sh"}); err == nil {
		t.Fatal("an ssh option as host must be refused")
	}
}
