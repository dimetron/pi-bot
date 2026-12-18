// Package sshproxy runs "ssh -N -D" tunnels and sends HTTP through them as a
// SOCKS5 proxy (spec 114). It uses the system ssh, so ~/.ssh/config, keys,
// ssh-agent and known_hosts apply, and BatchMode means it never prompts.
package sshproxy

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dimetron/pi-bot/internal/settings"
)

// Manager owns the tunnels, one per destination.
type Manager struct {
	// command builds the ssh process; tests swap in a fake.
	command func(args ...string) *exec.Cmd
	wait    time.Duration // how long a new tunnel may take to listen

	mu      sync.Mutex
	tunnels map[string]*tunnel
}

// New uses the ssh binary at path (usually /usr/bin/ssh).
func New(path string) *Manager {
	return &Manager{
		command: func(args ...string) *exec.Cmd { return exec.Command(path, args...) },
		wait:    15 * time.Second,
		tunnels: map[string]*tunnel{},
	}
}

// NewCommand runs ssh through cmd instead, for tests elsewhere (a fake ssh).
func NewCommand(cmd func(args ...string) *exec.Cmd) *Manager {
	m := New("")
	m.command = cmd
	return m
}

// Running reports whether the tunnel to d is up.
func (m *Manager) Running(d settings.SSHDest) bool {
	m.mu.Lock()
	t := m.tunnels[d.String()]
	m.mu.Unlock()
	return t != nil && t.alive()
}

// Path finds ssh: /usr/bin/ssh, else the PATH.
func Path() string {
	if _, err := os.Stat("/usr/bin/ssh"); err == nil {
		return "/usr/bin/ssh"
	}
	if p, err := exec.LookPath("ssh"); err == nil {
		return p
	}
	return "ssh"
}

func (m *Manager) tunnel(d settings.SSHDest) *tunnel {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := d.String()
	t := m.tunnels[key]
	if t == nil {
		t = &tunnel{m: m, dest: d}
		m.tunnels[key] = t
	}
	return t
}

// Transport sends requests through the tunnel to d, starting it on first
// use and once more if it died.
func (m *Manager) Transport(d settings.SSHDest) http.RoundTripper {
	t := m.tunnel(d)
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = func(*http.Request) (*url.URL, error) {
		port, err := t.ensure()
		if err != nil {
			return nil, startError{err}
		}
		return &url.URL{Scheme: "socks5", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}, nil
	}
	return &transport{t: t, base: base}
}

// Start opens the tunnel to d now, so a switch fails fast with ssh's error.
func (m *Manager) Start(d settings.SSHDest) error {
	_, err := m.tunnel(d).ensure()
	return err
}

// Stop ends the tunnel to d, if any.
func (m *Manager) Stop(d settings.SSHDest) {
	m.mu.Lock()
	t := m.tunnels[d.String()]
	m.mu.Unlock()
	if t != nil {
		t.stop()
	}
}

// Close ends every tunnel (app quit).
func (m *Manager) Close() {
	m.mu.Lock()
	ts := make([]*tunnel, 0, len(m.tunnels))
	for _, t := range m.tunnels {
		ts = append(ts, t)
	}
	m.mu.Unlock()
	for _, t := range ts {
		t.stop()
	}
}

type transport struct {
	t    *tunnel
	base *http.Transport
}

// RoundTrip retries once on a fresh tunnel when the old one has died, if
// the request body can be replayed (gRPC-Web bodies can).
func (r *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	var se startError
	if err == nil || req.Context().Err() != nil || errors.As(err, &se) || r.t.alive() && !refused(err) {
		return resp, err
	}
	if req.Body != nil && req.Body != http.NoBody {
		if req.GetBody == nil {
			return resp, err
		}
		body, gerr := req.GetBody()
		if gerr != nil {
			return resp, err
		}
		req = req.Clone(req.Context())
		req.Body = body
	}
	r.t.stop()
	r.base.CloseIdleConnections()
	return r.base.RoundTrip(req)
}

func refused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }

// startError is a tunnel that could not start: retrying would only run ssh
// into the same refusal again.
type startError struct{ error }

func (e startError) Unwrap() error { return e.error }

type tunnel struct {
	m    *Manager
	dest settings.SSHDest

	mu   sync.Mutex
	cmd  *exec.Cmd
	port int
	done chan struct{} // closed when ssh exits
	errb *tail
}

func (t *tunnel) alive() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done == nil {
		return false
	}
	select {
	case <-t.done:
		return false
	default:
		return true
	}
}

// ensure returns the SOCKS port of a running tunnel, starting one if needed.
func (t *tunnel) ensure() (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done != nil {
		select {
		case <-t.done:
		default:
			return t.port, nil
		}
	}
	port, err := freePort()
	if err != nil {
		return 0, err
	}
	args := append([]string{"-N", "-D", "127.0.0.1:" + strconv.Itoa(port),
		"-o", "ExitOnForwardFailure=yes", "-o", "BatchMode=yes",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3"}, t.dest.Args()...)
	cmd := t.m.command(args...)
	errb := &tail{}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, errb
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("ssh %s: %w", t.dest.Display(), err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }() // reaps the process
	t.cmd, t.port, t.done, t.errb = cmd, port, done, errb

	deadline := time.Now().Add(t.m.wait)
	for {
		if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond); err == nil {
			c.Close()
			return port, nil
		}
		select {
		case <-done:
			return 0, fmt.Errorf("ssh %s: %s", t.dest.Display(), errb.last("exited"))
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			kill(cmd, done)
			return 0, fmt.Errorf("ssh %s: no tunnel after %s (%s)", t.dest.Display(), t.m.wait, errb.last("no output"))
		}
	}
}

func (t *tunnel) stop() {
	t.mu.Lock()
	cmd, done := t.cmd, t.done
	t.cmd, t.done = nil, nil
	t.mu.Unlock()
	if cmd != nil {
		kill(cmd, done)
	}
}

// kill asks ssh to end, then forces it after 2 s, and waits for the reaper.
func kill(cmd *exec.Cmd, done chan struct{}) {
	if cmd.Process.Signal(syscall.SIGTERM) != nil {
		cmd.Process.Kill()
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cmd.Process.Kill()
		<-done
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// tail keeps the last few KB of ssh's stderr for error messages.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

// last is the last non-empty line, or fallback.
func (t *tail) last(fallback string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := bytes.Split(bytes.TrimSpace(t.b), []byte("\n"))
	if l := strings.TrimSpace(string(lines[len(lines)-1])); l != "" {
		return l
	}
	return fallback
}
