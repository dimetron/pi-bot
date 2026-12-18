// Package settings stores the desktop app's preferences (kagent profiles,
// the agent computer and Langfuse) as JSON in the user's config directory.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Settings is the saved preference file. Empty fields mean "use the default".
type Settings struct {
	// Saved kagent servers (spec 113) and the one in use. The built-in
	// default (DefaultProfile) is not in the list; its proxy is DefaultProxy.
	Profiles      []Profile `json:"profiles,omitempty"`
	ActiveProfile string    `json:"activeProfile,omitempty"`
	DefaultProxy  Proxy     `json:"defaultProxy,omitempty"`
	// KagentURL is the single endpoint of files written before spec 113.
	// Load moves it into a profile, so it is always empty after Load.
	KagentURL string `json:"kagentUrl,omitempty"`
	// The agent computer's screen viewer (mcp-desktop's desktop-gw) and its
	// token, which the viewer reads from the URL fragment.
	AgentComputerURL   string `json:"agentComputerUrl,omitempty"`
	AgentComputerToken string `json:"agentComputerToken,omitempty"`
	// Langfuse, where chat ratings go (spec 105). The secret key, like the
	// token above, never leaves this file and the Go process.
	LangfuseHost      string `json:"langfuseHost,omitempty"`
	LangfusePublicKey string `json:"langfusePublicKey,omitempty"`
	LangfuseSecretKey string `json:"langfuseSecretKey,omitempty"`
	// Sign-ins (spec 108): the Chrome profile folder and the sites whose
	// cookies are copied into the agent computer. Names only, never cookies.
	SignInProfile  string   `json:"signInProfile,omitempty"`
	SignInSites    []string `json:"signInSites,omitempty"`
	SignInAutoSync bool     `json:"signInAutoSync,omitempty"`
	// Theme is the app's appearance (spec 117): ThemeLight, ThemeDark, or
	// empty to follow the OS. Read it through ThemeOf.
	Theme string `json:"theme,omitempty"`
}

// Themes (spec 117). ThemeSystem follows the OS appearance.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// ThemeOf normalizes a stored theme: anything unknown follows the OS.
func ThemeOf(v string) string {
	if v == ThemeLight || v == ThemeDark {
		return v
	}
	return ThemeSystem
}

// DefaultAgentComputerURL is the agent computer (mcp-desktop) on this machine,
// next to kagent.DefaultURL. A remote one is set in Settings.
const DefaultAgentComputerURL = "http://agent-computer.localhost:8080"

// Path is the settings file: <user config dir>/pi-bot/settings.json.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pi-bot", "settings.json"), nil
}

// Load reads the file; a missing file is not an error.
func Load(path string) (Settings, error) {
	var s Settings
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return Settings{}, fmt.Errorf("settings %s: %w", path, err)
	}
	if s.KagentURL != "" {
		// Keep the old file once, so an older PiBot can be restored (spec 113 §7).
		if f, err := os.OpenFile(path+".pre-113", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			_, _ = f.Write(b)
			f.Close()
		}
		s.migrate()
	}
	return s, nil
}

// Save writes the file atomically, readable by the user only.
func Save(path string, s Settings) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	// The file holds the agent computer token. MkdirAll keeps an existing
	// directory's mode, so tighten it; CreateTemp makes a fresh 0600 file
	// (a leftover temp file with wider permissions is never reused).
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// NormalizeURL checks a kagent endpoint (the kagent UI origin, whose
// gRPC-Web API is under /api) and returns it without a trailing slash.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	switch {
	case raw == "" || err != nil:
		return "", errors.New("enter a URL such as https://kagent.<tailnet>.ts.net")
	case u.Scheme != "http" && u.Scheme != "https":
		return "", errors.New("the URL must start with https:// or http://")
	case u.Host == "":
		return "", errors.New("the URL has no host name")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return "", errors.New("leave out credentials, query and fragment")
	}
	out := strings.TrimRight(u.String(), "/")
	if strings.HasSuffix(out, "/api") {
		return "", errors.New("give the kagent UI address without /api; pi-bot adds it")
	}
	return out, nil
}
