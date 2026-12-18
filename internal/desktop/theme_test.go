package desktop

import (
	"path/filepath"
	"testing"

	"github.com/dimetron/pi-bot/internal/settings"
)

func TestSetTheme(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	var events []any
	svc := New(feedbackAPI{}, "https://k.ts.net", nil, func(name string, v any) {
		if name == "theme" {
			events = append(events, v)
		}
	})
	svc.ConfigureSettings(SettingsConfig{Path: path, Default: "https://k.ts.net"})
	if got := svc.Theme(); got != "system" {
		t.Fatalf("default theme %q", got)
	}
	if err := svc.SetTheme("dark"); err != nil {
		t.Fatal(err)
	}
	if got := svc.Theme(); got != "dark" {
		t.Fatalf("theme %q", got)
	}
	if err := svc.SetTheme("blue"); err == nil {
		t.Fatal("blue: want an error")
	}
	if err := svc.SetTheme("system"); err != nil {
		t.Fatal(err)
	}
	if saved, _ := settings.Load(path); saved.Theme != "" {
		t.Fatalf("system stored as %q", saved.Theme)
	}
	if len(events) != 2 || events[0] != "dark" || events[1] != "system" {
		t.Fatalf("events %v", events)
	}
}
