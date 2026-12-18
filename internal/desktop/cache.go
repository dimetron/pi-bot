package desktop

import (
	"sync"
	"time"

	"github.com/dimetron/pi-bot/internal/kagent"
)

// Caches of spec 115, in memory only and per server (a switch clears them).
//
// A transcript is served from the cache only while kagent reports the chat's
// updatedAt unchanged (from the last Sessions call) and no turn has run on it
// since. The agent list is kept for agentsTTL.

const (
	historyCap = 50
	agentsTTL  = 30 * time.Second
)

type cache struct {
	mu      sync.Mutex
	updated map[string]time.Time // session id -> updatedAt from ListSessions
	history map[string]historyEntry
	agents  []kagent.Agent
	agentAt time.Time
}

type historyEntry struct {
	updated time.Time // the updatedAt it was loaded at
	used    time.Time // for evicting the least recently used
	view    HistoryView
}

func (c *cache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.updated, c.history, c.agents = nil, nil, nil
}

func (s *Service) noteUpdated(sessions []kagent.Session) {
	c := &s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.updated == nil {
		c.updated = map[string]time.Time{}
	}
	for _, x := range sessions {
		c.updated[x.ID] = x.UpdatedAt
	}
}

func (s *Service) cachedHistory(sessionID string) (HistoryView, bool) {
	if s.following(sessionID) {
		return HistoryView{}, false
	}
	c := &s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.history[sessionID]
	if !ok {
		return HistoryView{}, false
	}
	if u, known := c.updated[sessionID]; !known || !u.Equal(e.updated) {
		delete(c.history, sessionID)
		return HistoryView{}, false
	}
	e.used = time.Now()
	c.history[sessionID] = e
	return e.view, true
}

// storeHistory keeps a finished chat. Without a known updatedAt (a chat
// opened from a notification before its list loaded) there is nothing to
// validate against, so it isn't kept.
func (s *Service) storeHistory(sessionID string, v HistoryView) {
	if s.following(sessionID) {
		return
	}
	c := &s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	u, known := c.updated[sessionID]
	if !known {
		return
	}
	if c.history == nil {
		c.history = map[string]historyEntry{}
	}
	if _, ok := c.history[sessionID]; !ok && len(c.history) >= historyCap {
		var oldest string
		for id, e := range c.history {
			if oldest == "" || e.used.Before(c.history[oldest].used) {
				oldest = id
			}
		}
		delete(c.history, oldest)
	}
	c.history[sessionID] = historyEntry{updated: u, used: time.Now(), view: v}
}

func (s *Service) forgetHistory(sessionID string) {
	c := &s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.history, sessionID)
}

// following reports whether a turn of this app runs in the chat.
func (s *Service) following(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.turns {
		if t.sessionID == sessionID {
			return true
		}
	}
	return false
}

func (s *Service) cachedAgents() ([]kagent.Agent, bool) {
	c := &s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.agents == nil || time.Since(c.agentAt) > agentsTTL {
		return nil, false
	}
	return append([]kagent.Agent(nil), c.agents...), true
}

func (s *Service) storeAgents(a []kagent.Agent) {
	c := &s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	c.agents, c.agentAt = append([]kagent.Agent(nil), a...), time.Now()
}

func (s *Service) forgetAgents() {
	c := &s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	c.agents = nil
}
