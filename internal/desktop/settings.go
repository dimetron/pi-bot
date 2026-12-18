package desktop

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/dimetron/pi-bot/internal/feedback"
	"github.com/dimetron/pi-bot/internal/settings"
	"github.com/dimetron/pi-bot/internal/sshproxy"
)

// SettingsEvent tells the UI the kagent server changed, so it reloads everything.
const SettingsEvent = "settings"

// Endpoint is implemented by an API client whose kagent URL can change
// while it is in use (kagent.Client). Watcher and tray share that client,
// so they follow the switch too. rt carries the profile's proxy (spec 113).
type Endpoint interface {
	SetEndpoint(baseURL string, rt http.RoundTripper)
}

// SettingsConfig wires the settings window; main sets it.
type SettingsConfig struct {
	Path    string // settings file
	Source  string // where the URL in use came from: flag, env, profile or default
	Default string
	// Profile is the id of the profile in use at launch ("" with flag or env),
	// Proxy the proxy in use.
	Profile string
	Proxy   settings.Proxy
	// SSH runs the tunnels of SSH proxies (spec 114); nil: mode ssh fails.
	SSH *sshproxy.Manager
	// Dial returns a client for another URL through rt (nil: the default
	// transport), used to test a profile before saving.
	Dial func(url string, rt http.RoundTripper) API
}

// ConfigureSettings enables the settings window.
func (s *Service) ConfigureSettings(c SettingsConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = c
}

// SettingsView is what the settings window shows.
type SettingsView struct {
	KagentURL string `json:"kagentUrl"`
	Source    string `json:"source"`
	Default   string `json:"default"`
	Path      string `json:"path"`
	// The token itself never goes back to the UI.
	AgentComputerURL      string `json:"agentComputerUrl"`
	AgentComputerTokenSet bool   `json:"agentComputerTokenSet"`
	// Langfuse (spec 105); the secret key never goes back to the UI either.
	LangfuseHost      string `json:"langfuseHost"`
	LangfusePublicKey string `json:"langfusePublicKey"`
	LangfuseKeySet    bool   `json:"langfuseKeySet"`
}

func (s *Service) Settings() SettingsView {
	s.mu.Lock()
	view := SettingsView{KagentURL: s.url, Source: s.settings.Source, Default: s.settings.Default, Path: s.settings.Path}
	path := s.settings.Path
	s.mu.Unlock()
	saved, _ := settings.Load(path)
	view.AgentComputerURL = or(saved.AgentComputerURL, settings.DefaultAgentComputerURL)
	view.AgentComputerTokenSet = saved.AgentComputerToken != ""
	view.LangfuseHost = or(saved.LangfuseHost, feedback.DefaultHost)
	view.LangfusePublicKey = saved.LangfusePublicKey
	view.LangfuseKeySet = saved.LangfusePublicKey != "" && saved.LangfuseSecretKey != ""
	return view
}

func or(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// SaveAgentComputer stores the viewer URL and token. An empty token keeps
// the saved one, so the window can save a URL change without asking again.
func (s *Service) SaveAgentComputer(url, token string) (SettingsView, error) {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	if path == "" {
		return SettingsView{}, errors.New("settings are not available")
	}
	u, err := settings.NormalizeURL(or(url, settings.DefaultAgentComputerURL))
	if err != nil {
		return SettingsView{}, err
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	saved, err := settings.Load(path)
	if err != nil {
		return SettingsView{}, err
	}
	saved.AgentComputerURL = u
	if t := strings.TrimSpace(token); t != "" {
		saved.AgentComputerToken = strings.TrimPrefix(t, "Bearer ")
	}
	if err := settings.Save(path, saved); err != nil {
		return SettingsView{}, err
	}
	return s.Settings(), nil
}

// AgentComputerLink is the viewer URL with the token in the fragment, which
// the browser never sends to the server; the page trades it for a ticket.
// It is a function, not a method, so Wails doesn't bind it: the token never
// reaches the webview, and only the Go shell opens the link.
func AgentComputerLink(s *Service) (string, error) {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	saved, err := settings.Load(path)
	if err != nil {
		return "", err
	}
	if saved.AgentComputerToken == "" {
		return "", errors.New("no agent computer token yet: add it in Settings")
	}
	return or(saved.AgentComputerURL, settings.DefaultAgentComputerURL) + "/#token=" + url.QueryEscape(saved.AgentComputerToken), nil
}
