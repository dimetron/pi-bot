package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dimetron/pi-bot/internal/settings"
)

// ComputerStatus is the agent computer's Substrate sandbox, as reported by
// agent-computer-proxy (deploy/agent-computer.yaml). State is "awake",
// "asleep" (suspended; the next request wakes it), "starting" or "missing"
// (no sandbox yet; the first request creates one).
type ComputerStatus struct {
	State        string    `json:"state"`
	SandboxID    string    `json:"sandboxId,omitempty"`
	RuntimeState string    `json:"runtimeState,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitempty"`
	IdleSleep    string    `json:"idleSleep,omitempty"`
}

// AgentComputerStatus reads the state without waking the computer.
// An awake computer in a new sandbox may trigger a sign-in auto-sync.
func (s *Service) AgentComputerStatus() (ComputerStatus, error) {
	st, err := s.computer(http.MethodGet, "status", 15*time.Second)
	if err == nil {
		s.autoSync(st)
	}
	return st, err
}

// WakeAgentComputer resumes the sandbox and waits until the desktop answers.
func (s *Service) WakeAgentComputer() (ComputerStatus, error) {
	st, err := s.computer(http.MethodPost, "wake", 4*time.Minute)
	if err == nil {
		s.autoSync(st)
	}
	return st, err
}

// SleepAgentComputer suspends the sandbox. Agents and viewers wake it again.
func (s *Service) SleepAgentComputer() (ComputerStatus, error) {
	return s.computer(http.MethodPost, "sleep", 2*time.Minute)
}

func (s *Service) computer(method, action string, timeout time.Duration) (ComputerStatus, error) {
	s.mu.Lock()
	path := s.settings.Path
	client := s.computerHTTP
	s.mu.Unlock()
	saved, err := settings.Load(path)
	if err != nil {
		return ComputerStatus{}, err
	}
	if saved.AgentComputerToken == "" {
		return ComputerStatus{}, errors.New("no agent computer token yet: add it in Settings")
	}
	if client == nil {
		client = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	base := or(saved.AgentComputerURL, settings.DefaultAgentComputerURL)
	req, err := http.NewRequestWithContext(ctx, method, base+"/computer/"+action, nil)
	if err != nil {
		return ComputerStatus{}, err
	}
	req.Header.Set("Authorization", "Bearer "+saved.AgentComputerToken)
	resp, err := client.Do(req)
	if err != nil {
		return ComputerStatus{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if resp.StatusCode == http.StatusNotFound {
			return ComputerStatus{}, errors.New("this agent computer has no sleep/wake control (not running in Substrate)")
		}
		return ComputerStatus{}, fmt.Errorf("agent computer %s: %s %s", action, resp.Status, strings.TrimSpace(string(b)))
	}
	var st ComputerStatus
	return st, json.NewDecoder(resp.Body).Decode(&st)
}

// ComputerTicket lets the chat window open one of the agent computer's
// WebSockets itself (spec 103, spec 118): WSURL is desktop-gw's /ws/screen or
// /ws/shell endpoint and Ticket a single-use, short-lived (60 s in desktop-gw)
// credential for it, so the token stays in Go. Control is false when
// desktop-gw runs view-only.
type ComputerTicket struct {
	WSURL   string `json:"wsUrl"`
	Ticket  string `json:"ticket"`
	Control bool   `json:"control"`
}

// AgentComputerTicket asks desktop-gw (through agent-computer-proxy, which
// wakes a sleeping computer) for a screen ticket. Call it for every connect.
func (s *Service) AgentComputerTicket() (ComputerTicket, error) {
	return s.computerTicket("")
}

// AgentComputerShellTicket asks desktop-gw for a /ws/shell ticket (spec 118).
// Each ticket opens one new shell.
func (s *Service) AgentComputerShellTicket() (ComputerTicket, error) {
	return s.computerTicket("shell")
}

func (s *Service) computerTicket(scope string) (ComputerTicket, error) {
	s.mu.Lock()
	path := s.settings.Path
	client := s.computerHTTP
	s.mu.Unlock()
	saved, err := settings.Load(path)
	if err != nil {
		return ComputerTicket{}, err
	}
	if saved.AgentComputerToken == "" {
		return ComputerTicket{}, errors.New("no agent computer token yet: add it in Settings")
	}
	if client == nil {
		client = http.DefaultClient
	}
	base := or(saved.AgentComputerURL, settings.DefaultAgentComputerURL)
	var ws string
	switch {
	case strings.HasPrefix(base, "https://"):
		ws = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		ws = "ws://" + strings.TrimPrefix(base, "http://")
	default:
		return ComputerTicket{}, fmt.Errorf("agent computer URL %q is not http(s)", base)
	}
	endpoint, socket := base+"/ticket", "/ws/screen"
	if scope != "" {
		endpoint, socket = endpoint+"?scope="+scope, "/ws/"+scope
	}
	// The first request after a sleep waits while the computer wakes (~4 s).
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return ComputerTicket{}, err
	}
	req.Header.Set("Authorization", "Bearer "+saved.AgentComputerToken)
	resp, err := client.Do(req)
	if err != nil {
		return ComputerTicket{}, err
	}
	defer resp.Body.Close()
	if scope == "shell" && resp.StatusCode == http.StatusForbidden {
		return ComputerTicket{}, errors.New("the shell is turned off on this agent computer")
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return ComputerTicket{}, fmt.Errorf("agent computer ticket: %s %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var t struct {
		ComputerTicket
		Scope string `json:"scope"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return ComputerTicket{}, fmt.Errorf("agent computer ticket: %w", err)
	}
	if t.Ticket == "" {
		return ComputerTicket{}, errors.New("agent computer ticket: empty ticket")
	}
	// An older desktop-gw ignores the scope and hands out a screen ticket.
	if t.Scope != scope {
		return ComputerTicket{}, errors.New("this agent computer image has no shell yet (needs desktop-gw with /ws/shell)")
	}
	t.WSURL = ws + socket
	return t.ComputerTicket, nil
}
