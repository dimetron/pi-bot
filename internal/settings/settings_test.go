package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pi-bot", "settings.json")
	if s, err := Load(path); err != nil || !reflect.DeepEqual(s, Settings{}) {
		t.Fatalf("missing file: %+v, %v", s, err)
	}
	want := Settings{Profiles: []Profile{{ID: "p-1", Name: "Green", KagentURL: "https://kagent.example.ts.net", Proxy: Proxy{Mode: ProxyNone}}}, ActiveProfile: "p-1", SignInProfile: "Default", SignInSites: []string{"github.com"}, SignInAutoSync: true}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", fi.Mode().Perm())
	}
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		" https://kagent.tail.ts.net/ ": "https://kagent.tail.ts.net",
		"http://127.0.0.1:18083":        "http://127.0.0.1:18083",
		"https://host/prefix/":          "https://host/prefix",
	} {
		if got, err := NormalizeURL(in); err != nil || got != want {
			t.Errorf("NormalizeURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "kagent.ts.net", "ftp://h", "https://", "https://u:p@h", "https://h/?q=1", "https://h/api"} {
		if _, err := NormalizeURL(bad); err == nil {
			t.Errorf("NormalizeURL(%q): want error", bad)
		}
	}
}

func TestSaveTightensModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pi-bot")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "settings.json")
	os.WriteFile(path+".tmp", []byte("{}"), 0o644) // left over by an older build
	if err := Save(path, Settings{AgentComputerToken: "s3cret", LangfuseSecretKey: "sk-lf-x"}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, want 0700", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", fi.Mode().Perm())
	}
	if got, _ := Load(path); got.AgentComputerToken != "s3cret" || got.LangfuseSecretKey != "sk-lf-x" {
		t.Errorf("got %+v", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "settings.json.*.tmp")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestThemeOf(t *testing.T) {
	for in, want := range map[string]string{"": "system", "system": "system", "light": "light", "dark": "dark", "Blue": "system"} {
		if got := ThemeOf(in); got != want {
			t.Errorf("ThemeOf(%q) = %q, want %q", in, got, want)
		}
	}
}
