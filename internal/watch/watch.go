// Package watch polls kagent scheduled runs and reports executions that finish
// while the app is running. Grok bots "delivered to this chat"; here a finished
// run becomes a macOS notification that opens the run's session.
package watch

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/kagent"
)

// Source is the subset of the kagent client the watcher reads.
type Source interface {
	Schedules(ctx context.Context) ([]kagent.Schedule, error)
	Executions(ctx context.Context, scheduleID string, limit int) ([]kagent.Execution, error)
	History(ctx context.Context, agent kagent.Ref, sessionID string) ([]chat.Message, error)
}

// Alert is one finished execution worth showing.
type Alert struct {
	ID        string     `json:"id"`
	Agent     kagent.Ref `json:"agent"`
	Schedule  string     `json:"schedule"`
	State     string     `json:"state"`
	SessionID string     `json:"sessionId"`
	Summary   string     `json:"summary"`
	At        time.Time  `json:"at"`
	Read      bool       `json:"read"`
}

// Watcher remembers which executions it has seen.
type Watcher struct {
	src    Source
	notify func(Alert)
	recent int

	mu      sync.Mutex
	gen     int // bumped by Reset; a poll from an older gen keeps nothing
	seeded  bool
	unseen  map[string]bool // schedules whose first poll failed, seeded on the next success
	seen    map[string]bool
	alerts  []Alert
	lastErr error
}

// New returns a watcher that calls notify for each newly finished execution.
func New(src Source, notify func(Alert)) *Watcher {
	return &Watcher{src: src, notify: notify, recent: 5, seen: map[string]bool{}, unseen: map[string]bool{}}
}

// Run polls until ctx ends. Each poll gets at most one interval, so a stalled
// connection can't stop the watcher for good.
func (w *Watcher) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		poll, cancel := context.WithTimeout(ctx, every)
		w.Poll(poll)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Poll checks every schedule once. The first poll only records what already
// finished, so starting the app does not replay old runs.
func (w *Watcher) Poll(ctx context.Context) {
	schedules, err := w.src.Schedules(ctx)
	w.setErr(err)
	if err != nil {
		return
	}
	w.mu.Lock()
	gen := w.gen
	seeding := !w.seeded
	w.seeded = true
	w.mu.Unlock()

	for _, s := range schedules {
		w.mu.Lock()
		first := seeding || w.unseen[s.ID]
		w.mu.Unlock()
		runs, err := w.src.Executions(ctx, s.ID, w.recent)
		if err != nil {
			w.setErr(err)
			if first {
				w.mu.Lock()
				w.unseen[s.ID] = true
				w.mu.Unlock()
			}
			continue
		}
		if first {
			w.mu.Lock()
			delete(w.unseen, s.ID)
			w.mu.Unlock()
		}
		for _, e := range runs {
			if !e.Done() || w.markSeen(e.ID) || first {
				continue
			}
			a := Alert{ID: e.ID, Agent: s.Agent, Schedule: s.Name, State: e.State, SessionID: e.SessionID, At: e.FinishedAt, Summary: e.Failure}
			if e.State == "SUCCEEDED" {
				a.Summary = w.lastReply(ctx, s.Agent, e.SessionID)
			}
			w.mu.Lock()
			if gen != w.gen { // the server changed while this poll ran
				w.mu.Unlock()
				return
			}
			w.alerts = append([]Alert{a}, w.alerts...)
			if len(w.alerts) > 50 {
				w.alerts = w.alerts[:50]
			}
			w.mu.Unlock()
			w.notify(a)
		}
	}
}

func (w *Watcher) markSeen(id string) (already bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	already = w.seen[id]
	w.seen[id] = true
	return already
}

func (w *Watcher) setErr(err error) {
	w.mu.Lock()
	w.lastErr = err
	w.mu.Unlock()
}

func (w *Watcher) lastReply(ctx context.Context, agent kagent.Ref, session string) string {
	if session == "" {
		return ""
	}
	msgs, err := w.src.History(ctx, agent, session)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == chat.RoleAgent {
			return Excerpt(msgs[i].Text, 180)
		}
	}
	return ""
}

// Reset forgets every run and alert, for a switch to another kagent server
// (spec 113): the next poll only seeds, as at start-up, and alerts that
// point at the old server's sessions are dropped.
func (w *Watcher) Reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.gen++
	w.seeded = false
	w.seen = map[string]bool{}
	w.unseen = map[string]bool{}
	w.alerts = nil
	w.lastErr = nil
}

// Alerts returns recent alerts, newest first, and the last poll error.
func (w *Watcher) Alerts() ([]Alert, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Alert(nil), w.alerts...), w.lastErr
}

// Unread counts alerts not yet opened.
func (w *Watcher) Unread() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, a := range w.alerts {
		if !a.Read {
			n++
		}
	}
	return n
}

// MarkRead marks one alert read, or all when id is "".
func (w *Watcher) MarkRead(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.alerts {
		if id == "" || w.alerts[i].ID == id {
			w.alerts[i].Read = true
		}
	}
}

// Excerpt flattens Markdown-ish text to one line of at most n runes.
func Excerpt(s string, n int) string {
	var parts []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#>*-| "))
		if line != "" && !strings.HasPrefix(line, "```") {
			parts = append(parts, strings.NewReplacer("**", "", "__", "", "`", "").Replace(line))
		}
	}
	out := []rune(strings.Join(parts, " "))
	if len(out) <= n {
		return string(out)
	}
	return strings.TrimSpace(string(out[:n-1])) + "…"
}
