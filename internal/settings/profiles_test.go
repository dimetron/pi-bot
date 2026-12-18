package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMigratesKagentURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	old := `{"kagentUrl":"https://kagent-green.tail.ts.net","agentComputerToken":"s3cret"}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.KagentURL != "" || len(s.Profiles) != 1 || s.ActiveProfile != s.Profiles[0].ID {
		t.Fatalf("migrated = %+v", s)
	}
	if p := s.Profiles[0]; p.Name != "kagent-green.tail.ts.net" || p.KagentURL != "https://kagent-green.tail.ts.net" || p.Proxy.Kind() != ProxySystem {
		t.Fatalf("profile = %+v", p)
	}
	if s.AgentComputerToken != "s3cret" {
		t.Fatal("migration lost other settings")
	}
	if b, err := os.ReadFile(path + ".pre-113"); err != nil || string(b) != old {
		t.Fatalf("backup = %q, %v", b, err)
	}
	// Saving writes the new shape; loading again changes nothing.
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), `"kagentUrl": "https://kagent-green`) && !strings.Contains(string(b), `"profiles"`) {
		t.Fatalf("saved = %s", b)
	}
	if s.Profiles[0].ID != "p-migrated" {
		t.Fatalf("id = %q, want the fixed migration id", s.Profiles[0].ID)
	}
	again, _ := Load(path)
	if len(again.Profiles) != 1 || again.Profiles[0].ID != s.Profiles[0].ID {
		t.Fatalf("reload = %+v", again)
	}
}

func TestNormalizeProxy(t *testing.T) {
	for in, want := range map[Proxy]Proxy{
		{}:                                {Mode: ProxyNone},
		{Mode: ProxyNone, URL: "ignored"}: {Mode: ProxyNone},
		{Mode: ProxyCustom, URL: " socks5://127.0.0.1:1080 "}: {Mode: ProxyCustom, URL: "socks5://127.0.0.1:1080"},
		{Mode: ProxyCustom, URL: "http://u:p@proxy:3128/"}:    {Mode: ProxyCustom, URL: "http://u:p@proxy:3128"},
		{Mode: ProxyCustom, URL: "https://proxy.example:443"}: {Mode: ProxyCustom, URL: "https://proxy.example:443"},
	} {
		if got, err := NormalizeProxy(in); err != nil || got != want {
			t.Errorf("NormalizeProxy(%+v) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []Proxy{
		{Mode: "weird"},
		{Mode: ProxyCustom},
		{Mode: ProxyCustom, URL: "ftp://h:21"},
		{Mode: ProxyCustom, URL: "socks5://h"},
		{Mode: ProxyCustom, URL: "http://h:1/x"},
		{Mode: ProxyCustom, URL: "http://h:1/?q"},
	} {
		if _, err := NormalizeProxy(bad); err == nil {
			t.Errorf("NormalizeProxy(%+v): want error", bad)
		}
	}
}

func TestProxyRedacted(t *testing.T) {
	p := Proxy{Mode: ProxyCustom, URL: "socks5://me:s3cret@10.0.0.5:1080"}
	if r := p.Redacted(); r != "socks5://me@10.0.0.5:1080" {
		t.Fatalf("redacted = %q", r)
	}
	if !p.HasPassword() || p.Host() != "10.0.0.5:1080" {
		t.Fatalf("password %v, host %q", p.HasPassword(), p.Host())
	}
	if (Proxy{Mode: ProxySystem, URL: "http://x:1"}).Redacted() != "" {
		t.Fatal("system proxy has no URL")
	}
}
