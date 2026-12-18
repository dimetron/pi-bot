package settings

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"strings"
)

// DefaultProfile is the id of the built-in profile (kagent.DefaultURL). It
// is never stored in Profiles; its proxy is Settings.DefaultProxy.
const DefaultProfile = "default"

// Proxy modes (spec 113). An empty mode is ProxyNone: connect directly.
const (
	ProxyNone   = "none"   // direct, ignoring HTTPS_PROXY and friends
	ProxySystem = "system" // from the environment, Go's default
	ProxyCustom = "custom" // URL below
	ProxySSH    = "ssh"    // URL ssh://[user@]host[:port]; the app runs ssh -D (spec 114)
)

// Profile is one saved kagent server.
type Profile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	KagentURL string `json:"kagentUrl"`
	Proxy     Proxy  `json:"proxy"`
}

// Proxy says how kagent traffic leaves the Mac. URL may hold user:pass,
// which never leaves this file and the Go process.
type Proxy struct {
	Mode string `json:"mode,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Kind is Mode with the empty default resolved.
func (p Proxy) Kind() string {
	if p.Mode == "" {
		return ProxyNone
	}
	return p.Mode
}

// Redacted is the proxy URL without its password, for views and logs.
func (p Proxy) Redacted() string {
	if p.Kind() == ProxySSH {
		return p.URL // never holds a password
	}
	if p.Kind() != ProxyCustom {
		return ""
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return ""
	}
	if u.User != nil {
		u.User = url.User(u.User.Username())
	}
	return u.String()
}

// HasPassword reports whether the custom proxy URL carries a password.
func (p Proxy) HasPassword() bool {
	u, err := url.Parse(p.URL)
	if err != nil || u.User == nil {
		return false
	}
	_, ok := u.User.Password()
	return ok
}

// NormalizeProxy checks a proxy: mode none or system takes no URL; custom
// needs http://, https:// or socks5:// with a host and port.
func NormalizeProxy(p Proxy) (Proxy, error) {
	switch p.Kind() {
	case ProxyNone, ProxySystem:
		return Proxy{Mode: p.Kind()}, nil
	case ProxySSH:
		dest, err := ParseSSH(p.URL)
		if err != nil {
			return Proxy{}, err
		}
		return Proxy{Mode: ProxySSH, URL: dest.String()}, nil
	case ProxyCustom:
	default:
		return Proxy{}, errors.New("proxy mode must be none, system, custom or ssh")
	}
	raw := strings.TrimSpace(p.URL)
	u, err := url.Parse(raw)
	switch {
	case raw == "" || err != nil:
		return Proxy{}, errors.New("enter a proxy such as socks5://127.0.0.1:1080")
	case u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5":
		return Proxy{}, errors.New("the proxy must start with http://, https:// or socks5://")
	case u.Hostname() == "" || u.Port() == "":
		return Proxy{}, errors.New("the proxy needs a host and a port")
	case strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "":
		return Proxy{}, errors.New("leave out path, query and fragment from the proxy")
	}
	u.Path = ""
	return Proxy{Mode: ProxyCustom, URL: u.String()}, nil
}

// Host is the proxy's host:port, "ssh <destination>" for an SSH proxy,
// or "" without one.
func (p Proxy) Host() string {
	if p.Kind() == ProxySSH {
		if d, err := ParseSSH(p.URL); err == nil {
			return "ssh " + d.Display()
		}
		return ""
	}
	if p.Kind() != ProxyCustom {
		return ""
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return ""
	}
	return net.JoinHostPort(u.Hostname(), u.Port())
}

// NewProfileID returns a random id such as p-3f9a01bc.
func NewProfileID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "p-" + hex.EncodeToString(b)
}

// Profile returns the saved profile with id, ok=false if there is none.
// The built-in default is not in the list; see DefaultProfile.
func (s Settings) Profile(id string) (Profile, bool) {
	for _, p := range s.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// migrate turns the single kagentUrl of older files into a profile.
func (s *Settings) migrate() {
	if s.KagentURL == "" {
		return
	}
	if len(s.Profiles) == 0 {
		name := s.KagentURL
		if u, err := url.Parse(s.KagentURL); err == nil && u.Host != "" {
			name = u.Hostname()
		}
		// A fixed id: until the next Save every Load migrates again, and the
		// profile in use must keep its id across those loads.
		id := "p-migrated"
		s.Profiles = []Profile{{ID: id, Name: name, KagentURL: s.KagentURL, Proxy: Proxy{Mode: ProxySystem}}}
		s.ActiveProfile = id
	}
	s.KagentURL = ""
}
