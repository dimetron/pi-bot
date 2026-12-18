package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dimetron/pi-bot/internal/browsercookies"
	"github.com/dimetron/pi-bot/internal/settings"
)

// Sign-ins (spec 108): the cookies of sites the user ticks are copied from
// the Mac's Chrome into the agent computer's Chromium. The cookies are read,
// posted to desktop-gw and dropped here in Go; every value the frontend gets
// is a site name or a count.

// SignInsEvent tells the UI the agent computer's sign-ins changed (an
// automatic sync ran), so the agent computer card refreshes.
const SignInsEvent = "signins"

// SignInView is the Sign-ins section of Settings.
type SignInView struct {
	Supported bool                     `json:"supported"` // macOS with Chrome
	Error     string                   `json:"error,omitempty"`
	Profiles  []browsercookies.Profile `json:"profiles"`
	Profile   string                   `json:"profile"`
	Sites     []string                 `json:"sites"` // ticked
	AutoSync  bool                     `json:"autoSync"`
}

// SignInSite is one site in the chosen profile, with its cookie count.
type SignInSite struct {
	Site    string `json:"site"`
	Cookies int    `json:"cookies"`
	Ticked  bool   `json:"ticked"`
}

// SignInFailure is a site whose cookies didn't all reach the agent computer.
type SignInFailure struct {
	Site   string `json:"site"`
	Reason string `json:"reason"`
}

// SignInResult reports a sync or a removal. It never holds a cookie value.
type SignInResult struct {
	Cookies int             `json:"cookies"` // set (sync) or deleted (remove)
	Sites   []string        `json:"sites"`
	Failed  []SignInFailure `json:"failed,omitempty"`
	Skipped map[string]int  `json:"skipped,omitempty"` // by browsercookies reason
}

// SignedIn is a site the agent computer holds cookies for.
type SignedIn struct {
	Site    string `json:"site"`
	Cookies int    `json:"cookies"`
}

// signInConfig is where cookies come from; tests replace it.
type signInConfig struct {
	chromeDir string
	keys      browsercookies.KeySource
	now       func() time.Time
}

// errNoSignIns is what an agent computer image without /cookies answers.
var errNoSignIns = errors.New("the agent computer doesn't support sign-ins yet (update its desktop image)")

// desktop-gw takes at most 5000 cookies and 2 MiB per POST /cookies.
const (
	batchCookies = 1000
	batchBytes   = 1536 << 10
)

func (s *Service) signIns() (signInConfig, error) {
	s.mu.Lock()
	c := s.signInCfg
	s.mu.Unlock()
	if c.chromeDir == "" {
		if runtime.GOOS != "darwin" {
			return c, errors.New("sign-ins work on macOS only")
		}
		dir, err := browsercookies.ChromeDir()
		if err != nil {
			return c, err
		}
		c.chromeDir = dir
	}
	if c.keys == nil {
		c.keys = browsercookies.ChromeKeychain
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c, nil
}

// SignIns returns the saved choice and the Chrome profiles found.
func (s *Service) SignIns() SignInView {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	saved, _ := settings.Load(path)
	view := SignInView{Profile: saved.SignInProfile, Sites: saved.SignInSites, AutoSync: saved.SignInAutoSync}
	if view.Sites == nil {
		view.Sites = []string{}
	}
	cfg, err := s.signIns()
	if err == nil {
		view.Profiles, err = browsercookies.Profiles(cfg.chromeDir)
	}
	if err != nil {
		view.Error = err.Error()
		view.Profiles = []browsercookies.Profile{}
		return view
	}
	view.Supported = true
	if view.Profile == "" && len(view.Profiles) > 0 {
		view.Profile = view.Profiles[0].Dir // Default sorts first
	}
	return view
}

// SignInSites lists the sites of a profile by cookie count. Reading names
// needs no Keychain access, so it never prompts.
func (s *Service) SignInSites(profile string) ([]SignInSite, error) {
	cfg, err := s.signIns()
	if err != nil {
		return nil, err
	}
	file, err := browsercookies.CookiesFile(cfg.chromeDir, profile)
	if err != nil {
		return nil, err
	}
	ctx, cancel := timeout()
	defer cancel()
	counts, err := browsercookies.Sites(ctx, file)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	saved, _ := settings.Load(path)
	ticked := map[string]bool{}
	if saved.SignInProfile == profile || saved.SignInProfile == "" {
		for _, t := range saved.SignInSites {
			ticked[t] = true
		}
	}
	out := make([]SignInSite, 0, len(counts))
	for site, n := range counts {
		if site == "" {
			continue
		}
		out = append(out, SignInSite{Site: site, Cookies: n, Ticked: ticked[site]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ticked != out[j].Ticked {
			return out[i].Ticked
		}
		if out[i].Cookies != out[j].Cookies {
			return out[i].Cookies > out[j].Cookies
		}
		return out[i].Site < out[j].Site
	})
	return out, nil
}

// SaveSignIns stores the profile, the ticked sites and the auto-sync switch.
// Sites that were ticked before and aren't now are removed from the agent
// computer, so unticking one signs the agents out of it.
func (s *Service) SaveSignIns(profile string, sites []string, autoSync bool) (SignInView, error) {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	if path == "" {
		return SignInView{}, errors.New("settings are not available")
	}
	cfg, err := s.signIns()
	if err != nil {
		return SignInView{}, err
	}
	if _, err := browsercookies.CookiesFile(cfg.chromeDir, profile); err != nil {
		return SignInView{}, err
	}
	clean := normalizeSites(sites)
	s.saveMu.Lock()
	saved, err := settings.Load(path)
	if err != nil {
		s.saveMu.Unlock()
		return SignInView{}, err
	}
	var dropped []string
	for _, old := range saved.SignInSites {
		if !slices.Contains(clean, old) || saved.SignInProfile != profile {
			dropped = append(dropped, old)
		}
	}
	saved.SignInProfile, saved.SignInSites, saved.SignInAutoSync = profile, clean, autoSync
	err = settings.Save(path, saved)
	s.saveMu.Unlock()
	if err != nil {
		return SignInView{}, err
	}
	view := s.SignIns()
	if len(dropped) > 0 && saved.AgentComputerToken != "" {
		if _, err := s.removeSites(dropped); err != nil {
			view.Error = "Saved, but removing unticked sites from the agent computer failed: " + err.Error()
		}
	}
	return view, nil
}

func normalizeSites(sites []string) []string {
	out := []string{}
	for _, raw := range sites {
		site := browsercookies.Site(raw)
		if site != "" && !strings.ContainsAny(site, "/?#: ") && !slices.Contains(out, site) {
			out = append(out, site)
		}
	}
	sort.Strings(out)
	return out
}

// SyncSignIns copies the ticked sites' cookies into the agent computer. The
// first sync shows macOS's Keychain prompt for "Chrome Safe Storage".
func (s *Service) SyncSignIns() (SignInResult, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.syncSignIns()
}

func (s *Service) syncSignIns() (SignInResult, error) {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	saved, err := settings.Load(path)
	if err != nil {
		return SignInResult{}, err
	}
	if len(saved.SignInSites) == 0 {
		return SignInResult{}, errors.New("tick at least one site in Settings → Sign-ins")
	}
	// Check before reading cookies, so a sync that can't go anywhere never
	// shows the Keychain prompt.
	if saved.AgentComputerToken == "" {
		return SignInResult{}, errors.New("no agent computer token yet: add it in Settings")
	}
	cfg, err := s.signIns()
	if err != nil {
		return SignInResult{}, err
	}
	file, err := browsercookies.CookiesFile(cfg.chromeDir, or(saved.SignInProfile, "Default"))
	if err != nil {
		return SignInResult{}, err
	}
	// The Keychain prompt waits for the user, so allow a few minutes.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cookies, skipped, err := browsercookies.Read(ctx, file, saved.SignInSites, cfg.keys, cfg.now())
	if err != nil {
		return SignInResult{}, err
	}
	res := SignInResult{Sites: []string{}}
	if len(skipped) > 0 {
		res.Skipped = skipped
	}
	found := map[string]bool{}
	for _, c := range cookies {
		found[browsercookies.Site(c.Domain)] = true
	}
	for _, site := range saved.SignInSites {
		if !found[site] {
			res.Failed = append(res.Failed, SignInFailure{Site: site, Reason: "no cookies in this Chrome profile"})
		}
	}
	failed := map[string]string{}
	for _, batch := range batches(cookies) {
		var reply struct {
			Set    int `json:"set"`
			Failed []struct {
				Domain string `json:"domain"`
				Reason string `json:"reason"`
			} `json:"failed"`
		}
		if err := s.gw(ctx, http.MethodPost, "/cookies", map[string]any{"cookies": batch}, &reply); err != nil {
			return SignInResult{}, err
		}
		res.Cookies += reply.Set
		for _, f := range reply.Failed {
			failed[browsercookies.Site(f.Domain)] = f.Reason
		}
	}
	for site, reason := range failed {
		res.Failed = append(res.Failed, SignInFailure{Site: site, Reason: reason})
	}
	sort.Slice(res.Failed, func(i, j int) bool { return res.Failed[i].Site < res.Failed[j].Site })
	for _, site := range saved.SignInSites {
		if found[site] && failed[site] == "" {
			res.Sites = append(res.Sites, site)
		}
	}
	log.Printf("sign-ins: synced %d cookies for %d sites (%d failed)", res.Cookies, len(res.Sites), len(res.Failed))
	return res, nil
}

// batches splits cookies to stay under desktop-gw's request limits.
func batches(cookies []browsercookies.Cookie) [][]browsercookies.Cookie {
	var out [][]browsercookies.Cookie
	var cur []browsercookies.Cookie
	size := 0
	for _, c := range cookies {
		n := len(c.Name) + len(c.Value) + len(c.Domain) + len(c.Path) + 256
		if len(cur) > 0 && (len(cur) >= batchCookies || size+n > batchBytes) {
			out = append(out, cur)
			cur, size = nil, 0
		}
		cur = append(cur, c)
		size += n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// RemoveSignIns deletes the ticked sites' cookies from the agent computer.
func (s *Service) RemoveSignIns() (SignInResult, error) {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	saved, err := settings.Load(path)
	if err != nil {
		return SignInResult{}, err
	}
	if len(saved.SignInSites) == 0 {
		return SignInResult{}, errors.New("no sites are ticked")
	}
	return s.removeSites(saved.SignInSites)
}

func (s *Service) removeSites(sites []string) (SignInResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res := SignInResult{Sites: []string{}}
	for _, site := range sites {
		var reply struct {
			Deleted int `json:"deleted"`
		}
		if err := s.gw(ctx, http.MethodDelete, "/cookies?domain="+url.QueryEscape(site), nil, &reply); err != nil {
			if errors.Is(err, errNoSignIns) {
				return res, err
			}
			res.Failed = append(res.Failed, SignInFailure{Site: site, Reason: err.Error()})
			continue
		}
		res.Cookies += reply.Deleted
		res.Sites = append(res.Sites, site)
	}
	return res, nil
}

// AgentComputerSignIns lists the sites the agent computer holds cookies for,
// ticked ones first. It goes to desktop-gw, so it wakes a sleeping computer:
// the card calls it only while the computer is awake.
func (s *Service) AgentComputerSignIns() ([]SignedIn, error) {
	ctx, cancel := timeout()
	defer cancel()
	var domains map[string]int
	if err := s.gw(ctx, http.MethodGet, "/cookies/domains", nil, &domains); err != nil {
		return nil, err
	}
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	saved, _ := settings.Load(path)
	bySite := map[string]int{}
	for d, n := range domains {
		bySite[browsercookies.Site(d)] += n
	}
	out := make([]SignedIn, 0, len(bySite))
	for site, n := range bySite {
		out = append(out, SignedIn{Site: site, Cookies: n})
	}
	sort.Slice(out, func(i, j int) bool {
		ti, tj := slices.Contains(saved.SignInSites, out[i].Site), slices.Contains(saved.SignInSites, out[j].Site)
		if ti != tj {
			return ti
		}
		return out[i].Site < out[j].Site
	})
	return out, nil
}

// autoSync runs when the status shows the computer awake in a sandbox this
// app hasn't synced into: if the switch is on and none of the ticked sites
// are there (a fresh sandbox lost them), it syncs once in the background.
func (s *Service) autoSync(st ComputerStatus) {
	if st.State != "awake" || st.SandboxID == "" {
		return
	}
	s.mu.Lock()
	path := s.settings.Path
	if s.syncedSandbox == st.SandboxID {
		s.mu.Unlock()
		return
	}
	s.syncedSandbox = st.SandboxID
	s.mu.Unlock()
	saved, err := settings.Load(path)
	if err != nil || !saved.SignInAutoSync || len(saved.SignInSites) == 0 || saved.AgentComputerToken == "" {
		return
	}
	go func() {
		if !s.syncMu.TryLock() {
			return // a sync is already running
		}
		defer s.syncMu.Unlock()
		have, err := s.AgentComputerSignIns()
		if err != nil {
			log.Printf("sign-ins: auto-sync check: %v", err)
			return
		}
		for _, h := range have {
			if slices.Contains(saved.SignInSites, h.Site) {
				return // already signed in; nothing was lost
			}
		}
		if _, err := s.syncSignIns(); err != nil {
			log.Printf("sign-ins: auto-sync: %v", err)
			return
		}
		s.emit(SignInsEvent, nil)
	}()
}

// gw calls desktop-gw through agent-computer-proxy with the saved token and
// decodes the JSON reply into out. The token and the body stay in Go.
func (s *Service) gw(ctx context.Context, method, path string, body, out any) error {
	s.mu.Lock()
	settingsPath := s.settings.Path
	client := s.computerHTTP
	s.mu.Unlock()
	saved, err := settings.Load(settingsPath)
	if err != nil {
		return err
	}
	if saved.AgentComputerToken == "" {
		return errors.New("no agent computer token yet: add it in Settings")
	}
	if client == nil {
		client = http.DefaultClient
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, or(saved.AgentComputerURL, settings.DefaultAgentComputerURL)+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+saved.AgentComputerToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return errNoSignIns
	case resp.StatusCode != http.StatusOK:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("agent computer sign-ins: %s %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
