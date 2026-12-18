package settings

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// SSHDest is where an SSH proxy connects (spec 114): an alias from
// ~/.ssh/config or a host, with an optional user and port.
type SSHDest struct {
	User string
	Host string
	Port int // 0: ssh's default or the config's
}

// sshName allows aliases, DNS names and IPv4; never a leading "-", so a
// destination can't become an ssh option.
var sshName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// ParseSSH reads "k3s", "user@host", "host:2222" or "ssh://user@host:2222".
func ParseSSH(raw string) (SSHDest, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return SSHDest{}, errors.New("enter an SSH host, such as k3s or user@host")
	}
	if !strings.HasPrefix(raw, "ssh://") {
		raw = "ssh://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "ssh" || u.Opaque != "" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return SSHDest{}, errors.New("an SSH host looks like k3s, user@host or host:2222")
	}
	d := SSHDest{Host: u.Hostname()}
	if !sshName.MatchString(d.Host) {
		return SSHDest{}, errors.New("the SSH host may use letters, digits, dot, dash and underscore only")
	}
	if u.User != nil {
		if _, ok := u.User.Password(); ok {
			return SSHDest{}, errors.New("leave the password out: SSH uses your keys and ssh-agent")
		}
		d.User = u.User.Username()
		if !sshName.MatchString(d.User) {
			return SSHDest{}, errors.New("the SSH user may use letters, digits, dot, dash and underscore only")
		}
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return SSHDest{}, errors.New("the SSH port must be 1 to 65535")
		}
		d.Port = n
	}
	return d, nil
}

// String is the ssh:// form stored in Proxy.URL.
func (d SSHDest) String() string { return "ssh://" + d.Display() }

// Display is user@host:port as typed, without the scheme.
func (d SSHDest) Display() string {
	s := d.Host
	if d.User != "" {
		s = d.User + "@" + s
	}
	if d.Port != 0 {
		s += ":" + strconv.Itoa(d.Port)
	}
	return s
}

// Args are ssh's arguments for the destination, ending with "--" and the
// host, so nothing after them is read as an option.
func (d SSHDest) Args() []string {
	var a []string
	if d.Port != 0 {
		a = append(a, "-p", strconv.Itoa(d.Port))
	}
	if d.User != "" {
		a = append(a, "-l", d.User)
	}
	return append(a, "--", d.Host)
}
