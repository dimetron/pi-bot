package main

import (
	"path/filepath"
	"testing"

	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/settings"
)

func TestEndpointPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("PIBOT_KAGENT_URL", "")
	t.Setenv("PIBOT_KAGENT_PROXY", "")
	check := func(name string, got launch, err error, url, source, profile, mode string) {
		t.Helper()
		if err != nil || got.url != url || got.source != source || got.profile != profile || got.proxy.Kind() != mode {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
	}
	l, err := endpoint("", "", path)
	check("default", l, err, kagent.DefaultURL, "default", settings.DefaultProfile, settings.ProxyNone)

	if err := settings.Save(path, settings.Settings{DefaultProxy: settings.Proxy{Mode: settings.ProxyNone}}); err != nil {
		t.Fatal(err)
	}
	l, err = endpoint("", "", path)
	check("default proxy", l, err, kagent.DefaultURL, "default", settings.DefaultProfile, settings.ProxyNone)

	green := settings.Profile{ID: "p-1", Name: "Green", KagentURL: "https://green.ts.net", Proxy: settings.Proxy{Mode: settings.ProxyCustom, URL: "socks5://127.0.0.1:1080"}}
	if err := settings.Save(path, settings.Settings{Profiles: []settings.Profile{green}, ActiveProfile: "p-1"}); err != nil {
		t.Fatal(err)
	}
	l, err = endpoint("", "", path)
	check("profile", l, err, "https://green.ts.net", "profile", "p-1", settings.ProxyCustom)

	if err := settings.Save(path, settings.Settings{Profiles: []settings.Profile{green}, ActiveProfile: "p-gone"}); err != nil {
		t.Fatal(err)
	}
	l, err = endpoint("", "", path)
	check("missing profile", l, err, kagent.DefaultURL, "default", settings.DefaultProfile, settings.ProxyNone)

	// Files from before spec 113 still pick their saved URL.
	if err := settings.Save(path, settings.Settings{KagentURL: "https://saved.ts.net"}); err != nil {
		t.Fatal(err)
	}
	l, err = endpoint("", "", path)
	check("migrated", l, err, "https://saved.ts.net", "profile", "p-migrated", settings.ProxySystem)

	t.Setenv("PIBOT_KAGENT_URL", "https://env.ts.net")
	t.Setenv("PIBOT_KAGENT_PROXY", "socks5://127.0.0.1:1080")
	l, err = endpoint("", "", path)
	check("env", l, err, "https://env.ts.net", "env", "", settings.ProxyCustom)
	l, err = endpoint("https://flag.ts.net", "none", path)
	check("flag", l, err, "https://flag.ts.net", "flag", "", settings.ProxyNone)
	l, err = endpoint("https://flag.ts.net", "ssh://admin@k3s", path)
	check("ssh", l, err, "https://flag.ts.net", "flag", "", settings.ProxySSH)
	if _, err := endpoint("https://flag.ts.net", "ssh://-oProxyCommand=x", path); err == nil {
		t.Fatal("an ssh option as -proxy host must fail")
	}
	if _, err := endpoint("https://flag.ts.net", "ftp://x:1", path); err == nil {
		t.Fatal("a bad -proxy must fail")
	}
}
