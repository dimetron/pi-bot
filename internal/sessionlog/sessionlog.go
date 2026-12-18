// Package sessionlog appends every chat turn the desktop app runs to a local
// log, one folder per kagent session in pi-go's layout (spec 111):
//
//	<root>/<session id>/meta.json     written once
//	<root>/<session id>/events.jsonl  one Record per line
//
// Logging never fails a turn: errors are reported once per session and
// otherwise ignored.
package sessionlog

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dimetron/pi-bot/internal/chat"
)

// Record types.
const (
	TypeSend    = "send"
	TypeRespond = "respond"
	TypeEvent   = "event"
	TypeError   = "error"
	TypeStop    = "stop"
)

// Record is one line of events.jsonl.
type Record struct {
	Time      time.Time      `json:"time"`
	MessageID string         `json:"messageId,omitempty"`
	Type      string         `json:"type"`
	Text      string         `json:"text,omitempty"`
	TaskID    string         `json:"taskId,omitempty"`
	Response  *chat.Response `json:"response,omitempty"`
	Event     *chat.Event    `json:"event,omitempty"`
	Error     string         `json:"error,omitempty"`
}

// Meta is meta.json.
type Meta struct {
	SessionID string    `json:"sessionId"`
	Agent     string    `json:"agent"`
	Created   time.Time `json:"created"`
}

// Root is PIBOT_SESSIONS_DIR, else $HOME/.pi-bot/agent/sessions.
func Root() string {
	if dir := strings.TrimSpace(os.Getenv("PIBOT_SESSIONS_DIR")); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi-bot", "agent", "sessions")
}

// Log writes session logs under a root folder. A nil *Log logs nothing.
type Log struct {
	root string
	now  func() time.Time

	mu     sync.Mutex
	failed map[string]bool // sessions whose failure was already reported
}

// New returns a log under root; an empty root logs nothing.
func New(root string) *Log {
	if root == "" {
		return nil
	}
	return &Log{root: root, now: time.Now, failed: map[string]bool{}}
}

// Append adds rec to the session's log, creating its folder and meta.json on
// first use. agent is "<namespace>/<name>".
func (l *Log) Append(sessionID, agent string, rec Record) {
	if l == nil || !safeID(sessionID) {
		return
	}
	if rec.Time.IsZero() {
		rec.Time = l.now().UTC()
	}
	if rec.Event != nil {
		rec.Event = redact(rec.Event)
	}
	line, err := json.Marshal(rec)
	if err != nil {
		l.report(sessionID, err)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.write(sessionID, agent, append(line, '\n')); err != nil {
		l.report(sessionID, err)
	}
}

func (l *Log) write(sessionID, agent string, line []byte) error {
	dir := filepath.Join(l.root, sessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	meta := filepath.Join(dir, "meta.json")
	if _, err := os.Stat(meta); os.IsNotExist(err) {
		b, _ := json.MarshalIndent(Meta{SessionID: sessionID, Agent: agent, Created: l.now().UTC()}, "", "  ")
		if err := os.WriteFile(meta, append(b, '\n'), 0o600); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// report logs a session's first failure only, so a full disk doesn't flood.
func (l *Log) report(sessionID string, err error) {
	if !l.failed[sessionID] {
		l.failed[sessionID] = true
		log.Printf("session log %s: %v", sessionID, err)
	}
}

// safeID admits a session id only as a single path element.
func safeID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\`) && !strings.Contains(id, "\x00")
}

// redact copies ev with tool image data replaced by its size, so a
// screenshot doesn't put megabytes into the log.
func redact(ev *chat.Event) *chat.Event {
	if ev.Tool == nil || len(ev.Tool.Images) == 0 {
		return ev
	}
	e, t := *ev, *ev.Tool
	t.Images = make([]chat.Image, len(ev.Tool.Images))
	for i, img := range ev.Tool.Images {
		t.Images[i] = chat.Image{MediaType: img.MediaType, Data: fmt.Sprintf("<%d bytes>", len(img.Data))}
	}
	e.Tool = &t
	return &e
}
