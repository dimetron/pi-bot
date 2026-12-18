package desktop

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dimetron/pi-bot/internal/settings"
	"github.com/dimetron/pi-bot/internal/sshproxy"
)

// Profiles (spec 113): saved kagent servers, each with an optional proxy.
// The built-in Default (settings.DefaultProfile) always comes first.

// DefaultProfileName labels the built-in profile.
const DefaultProfileName = "Default"

// ProfileView is one profile as the UI sees it: the proxy password never
// goes back, only whether one is saved.
type ProfileView struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	KagentURL        string `json:"kagentUrl"`
	ProxyMode        string `json:"proxyMode"`
	ProxyURL         string `json:"proxyUrl"` // without the password
	ProxyPasswordSet bool   `json:"proxyPasswordSet"`
	BuiltIn          bool   `json:"builtIn"`
}

// ProfilesView is the list plus which one is in use.
type ProfilesView struct {
	Profiles []ProfileView `json:"profiles"`
	// Active is the saved choice; InUse is "" while -url or
	// PIBOT_KAGENT_URL decides (Source flag or env).
	Active string `json:"active"`
	InUse  string `json:"inUse"`
	Source string `json:"source"`
	URL    string `json:"url"`
}

// ProfileInput is a profile from the Settings form. An empty ID adds one.
// A proxy URL with a user but no password keeps the saved password.
type ProfileInput struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	KagentURL string `json:"kagentUrl"`
	ProxyMode string `json:"proxyMode"`
	ProxyURL  string `json:"proxyUrl"`
}

// Transport is the HTTP transport for a proxy; nil means Go's default
// (which reads the environment, i.e. mode system). net/http dials http,
// https and socks5 proxies itself, so no extra dependency. Mode ssh goes
// through a tunnel that ssh opens (spec 114).
func Transport(p settings.Proxy, ssh *sshproxy.Manager) (http.RoundTripper, error) {
	switch p.Kind() {
	case settings.ProxySystem:
		return nil, nil
	case settings.ProxySSH:
		d, err := settings.ParseSSH(p.URL)
		if err != nil {
			return nil, err
		}
		if ssh == nil {
			return nil, errors.New("SSH proxies are not available in this build")
		}
		return ssh.Transport(d), nil
	case settings.ProxyNone, settings.ProxyCustom:
	default:
		return nil, fmt.Errorf("unknown proxy mode %q", p.Mode)
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	if p.Kind() == settings.ProxyCustom {
		u, err := url.Parse(p.URL)
		if err != nil {
			return nil, errors.New("bad proxy URL")
		}
		t.Proxy = http.ProxyURL(u)
	}
	return t, nil
}

func (s *Service) defaultProfile(saved settings.Settings) settings.Profile {
	s.mu.Lock()
	def := s.settings.Default
	s.mu.Unlock()
	return settings.Profile{ID: settings.DefaultProfile, Name: DefaultProfileName, KagentURL: def, Proxy: saved.DefaultProxy}
}

// lookup finds a profile, the built-in default included.
func (s *Service) lookup(saved settings.Settings, id string) (settings.Profile, bool) {
	if id == "" || id == settings.DefaultProfile {
		return s.defaultProfile(saved), true
	}
	return saved.Profile(id)
}

func view(p settings.Profile) ProfileView {
	return ProfileView{
		ID: p.ID, Name: p.Name, KagentURL: p.KagentURL,
		ProxyMode: p.Proxy.Kind(), ProxyURL: p.Proxy.Redacted(), ProxyPasswordSet: p.Proxy.HasPassword(),
		BuiltIn: p.ID == settings.DefaultProfile,
	}
}

func (s *Service) loadSaved() (settings.Settings, string, error) {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	if path == "" {
		return settings.Settings{}, "", errors.New("settings are not available")
	}
	saved, err := settings.Load(path)
	return saved, path, err
}

// Profiles lists the profiles, Default first.
func (s *Service) Profiles() (ProfilesView, error) {
	saved, _, err := s.loadSaved()
	if err != nil {
		return ProfilesView{}, err
	}
	return s.profilesView(saved), nil
}

func (s *Service) profilesView(saved settings.Settings) ProfilesView {
	v := ProfilesView{Profiles: []ProfileView{view(s.defaultProfile(saved))}, Active: settings.DefaultProfile}
	for _, p := range saved.Profiles {
		v.Profiles = append(v.Profiles, view(p))
	}
	if _, ok := saved.Profile(saved.ActiveProfile); ok {
		v.Active = saved.ActiveProfile
	}
	s.mu.Lock()
	v.Source, v.URL = s.settings.Source, s.url
	if v.Source != "flag" && v.Source != "env" {
		v.InUse = or(s.settings.Profile, settings.DefaultProfile)
	}
	s.mu.Unlock()
	return v
}

// resolveInput validates a form entry against the saved file. It returns
// the profile to store; for Default only the proxy counts.
func (s *Service) resolveInput(saved settings.Settings, in ProfileInput) (settings.Profile, error) {
	old, exists := s.lookup(saved, in.ID)
	if in.ID != "" && !exists {
		return settings.Profile{}, errors.New("that profile no longer exists")
	}
	proxy, err := settings.NormalizeProxy(settings.Proxy{Mode: in.ProxyMode, URL: in.ProxyURL})
	if err != nil {
		return settings.Profile{}, err
	}
	proxy = keepPassword(proxy, old.Proxy)
	if in.ID == settings.DefaultProfile {
		old.Proxy = proxy
		return old, nil
	}
	name := strings.TrimSpace(in.Name)
	if n := len([]rune(name)); n == 0 || n > 40 {
		return settings.Profile{}, errors.New("give the profile a name of 1 to 40 characters")
	}
	if strings.EqualFold(name, DefaultProfileName) {
		return settings.Profile{}, errors.New(`"Default" is the built-in profile; pick another name`)
	}
	for _, p := range saved.Profiles {
		if p.ID != in.ID && strings.EqualFold(p.Name, name) {
			return settings.Profile{}, fmt.Errorf("a profile named %q already exists", p.Name)
		}
	}
	u, err := settings.NormalizeURL(in.KagentURL)
	if err != nil {
		return settings.Profile{}, err
	}
	id := in.ID
	if id == "" {
		id = settings.NewProfileID()
	}
	return settings.Profile{ID: id, Name: name, KagentURL: u, Proxy: proxy}, nil
}

// keepPassword puts the saved password back into a proxy URL that names the
// same user at the same host without one, so Edit needn't ask again.
func keepPassword(in, saved settings.Proxy) settings.Proxy {
	if in.Kind() != settings.ProxyCustom || saved.Kind() != settings.ProxyCustom || in.HasPassword() || !saved.HasPassword() {
		return in
	}
	iu, err1 := url.Parse(in.URL)
	su, err2 := url.Parse(saved.URL)
	if err1 != nil || err2 != nil || iu.User == nil || iu.User.Username() != su.User.Username() || iu.Host != su.Host || iu.Scheme != su.Scheme {
		return in
	}
	pw, _ := su.User.Password()
	iu.User = url.UserPassword(iu.User.Username(), pw)
	return settings.Proxy{Mode: settings.ProxyCustom, URL: iu.String()}
}

// TestProfile connects with a form entry without saving or switching.
func (s *Service) TestProfile(in ProfileInput) Status {
	saved, _, err := s.loadSaved()
	if err != nil {
		return Status{URL: in.KagentURL, Error: err.Error()}
	}
	p, err := s.resolveInput(saved, in)
	if err != nil {
		return Status{URL: in.KagentURL, Error: err.Error()}
	}
	st := Status{URL: p.KagentURL, Profile: p.Name, Proxy: p.Proxy.Host()}
	ssh := s.sshManager()
	rt, err := Transport(p.Proxy, ssh)
	defer s.stopUnusedTunnel(p.Proxy)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	s.mu.Lock()
	dial := s.settings.Dial
	s.mu.Unlock()
	if dial == nil {
		st.Error = "settings are not available"
		return st
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	user, err := dial(p.KagentURL, rt).User(ctx)
	if err != nil {
		st.Error = withProxy(err, p.Proxy)
	}
	st.User = user
	return st
}

func withProxy(err error, p settings.Proxy) string {
	if h := p.Host(); h != "" {
		return fmt.Sprintf("%v (via proxy %s)", err, h)
	}
	return err.Error()
}

// SaveProfile adds or updates a profile. Saving the profile in use
// switches the running app to its new URL or proxy.
func (s *Service) SaveProfile(in ProfileInput) (ProfilesView, error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	saved, path, err := s.loadSaved()
	if err != nil {
		return ProfilesView{}, err
	}
	p, err := s.resolveInput(saved, in)
	if err != nil {
		return ProfilesView{}, err
	}
	if p.ID == settings.DefaultProfile {
		saved.DefaultProxy = p.Proxy
	} else if i := indexOf(saved, p.ID); i >= 0 {
		saved.Profiles[i] = p
	} else {
		saved.Profiles = append(saved.Profiles, p)
	}
	if err := settings.Save(path, saved); err != nil {
		return ProfilesView{}, err
	}
	if s.inUse(p.ID) {
		if err := s.switchTo(p); err != nil {
			return ProfilesView{}, err
		}
	}
	return s.profilesView(saved), nil
}

// RemoveProfile deletes a saved profile; removing the one in use switches
// to Default. Default itself can't be removed.
func (s *Service) RemoveProfile(id string) (ProfilesView, error) {
	if id == settings.DefaultProfile || id == "" {
		return ProfilesView{}, errors.New("the Default profile can't be removed")
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	saved, path, err := s.loadSaved()
	if err != nil {
		return ProfilesView{}, err
	}
	i := indexOf(saved, id)
	if i < 0 {
		return s.profilesView(saved), nil
	}
	saved.Profiles = append(saved.Profiles[:i:i], saved.Profiles[i+1:]...)
	if saved.ActiveProfile == id {
		saved.ActiveProfile = ""
	}
	if err := settings.Save(path, saved); err != nil {
		return ProfilesView{}, err
	}
	if s.inUse(id) {
		if err := s.switchTo(s.defaultProfile(saved)); err != nil {
			return ProfilesView{}, err
		}
	}
	return s.profilesView(saved), nil
}

// UseProfile saves id as the active profile and switches the running app,
// also when -url or PIBOT_KAGENT_URL chose the server at launch.
func (s *Service) UseProfile(id string) (ProfilesView, error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	saved, path, err := s.loadSaved()
	if err != nil {
		return ProfilesView{}, err
	}
	p, ok := s.lookup(saved, id)
	if !ok {
		return ProfilesView{}, errors.New("that profile no longer exists")
	}
	saved.ActiveProfile = ""
	if p.ID != settings.DefaultProfile {
		saved.ActiveProfile = p.ID
	}
	if err := settings.Save(path, saved); err != nil {
		return ProfilesView{}, err
	}
	if err := s.switchTo(p); err != nil {
		return ProfilesView{}, err
	}
	return s.profilesView(saved), nil
}

func indexOf(saved settings.Settings, id string) int {
	for i, p := range saved.Profiles {
		if p.ID == id {
			return i
		}
	}
	return -1
}

func (s *Service) inUse(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.settings.Source
	return src != "flag" && src != "env" && or(s.settings.Profile, settings.DefaultProfile) == id
}

// switchTo points the shared client at p, forgets the old server's runs and
// alerts, and tells the UI to start over.
func (s *Service) switchTo(p settings.Profile) error {
	rt, err := Transport(p.Proxy, s.sshManager())
	if err != nil {
		return err
	}
	s.mu.Lock()
	old := s.settings.Proxy
	s.mu.Unlock()
	s.DetachAll() // replies go on in the old server (spec 115)
	if ep, ok := s.api.(Endpoint); ok {
		ep.SetEndpoint(p.KagentURL, rt)
	}
	s.cache.clear()
	source := "profile"
	if p.ID == settings.DefaultProfile {
		source = "default"
	}
	s.mu.Lock()
	s.url, s.settings.Source, s.settings.Profile, s.settings.Proxy = p.KagentURL, source, p.ID, p.Proxy
	s.mu.Unlock()
	s.stopUnusedTunnel(old)
	if s.watcher != nil {
		s.watcher.Reset()
	}
	s.substrateMu.Lock()
	s.substrate = nil // the dashboards cache belongs to the old server
	s.substrateMu.Unlock()
	log.Printf("kagent endpoint %s (profile %s%s)", p.KagentURL, p.Name, via(p.Proxy))
	s.emit(SettingsEvent, nil)
	return nil
}

func (s *Service) sshManager() *sshproxy.Manager {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.SSH
}

// stopUnusedTunnel ends the SSH tunnel of p unless the server in use still
// goes through it (spec 114).
func (s *Service) stopUnusedTunnel(p settings.Proxy) {
	if p.Kind() != settings.ProxySSH {
		return
	}
	s.mu.Lock()
	cur, ssh := s.settings.Proxy, s.settings.SSH
	s.mu.Unlock()
	if ssh == nil || cur.Kind() == settings.ProxySSH && cur.URL == p.URL {
		return
	}
	if d, err := settings.ParseSSH(p.URL); err == nil {
		ssh.Stop(d)
	}
}

func via(p settings.Proxy) string {
	if h := p.Host(); h != "" {
		return ", via " + h
	}
	return ""
}
