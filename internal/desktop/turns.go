package desktop

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net"
	"strings"
	"time"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/grpcweb"
	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/sessionlog"
)

// Background chats (spec 115): a turn survives a dropped stream by
// re-attaching, leaving its chat detaches without cancelling, and a chat
// whose task still runs after a restart can be attached again.

// reconnectDelays is the wait before each reconnect attempt, about two
// minutes in all. Any event received resets the count.
var reconnectDelays = []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}

// retryable says whether a stream error may be retried on the same turn.
// kagent never runs an input twice (the same messageId subscribes to the task
// that took it), so a retry can't duplicate work.
func retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var st *grpcweb.Status
	if errors.As(err, &st) {
		if strings.Contains(st.Message, "input was not accepted") {
			return true // KAGENT_SEND_NOT_ACCEPTED, incl. RECOVERING
		}
		switch st.Code {
		case 4, 10, 13, 14: // DEADLINE_EXCEEDED, ABORTED, INTERNAL, UNAVAILABLE
			return true
		}
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, ": HTTP 4") { // grpcweb's non-200 answers
		return false
	}
	var ne net.Error
	return errors.As(err, &ne) || strings.Contains(msg, ": HTTP 5") ||
		strings.Contains(msg, "chat ended without a final task state") ||
		strings.Contains(msg, "EOF") || strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "connection refused") || strings.Contains(msg, "broken pipe")
}

// Attach follows a task that is still running in a chat, e.g. one started
// before the app restarted (History reports it as running).
func (s *Service) Attach(namespace, name, sessionID, taskID string) (Turn, error) {
	if sessionID == "" || taskID == "" {
		return Turn{}, errors.New("nothing to attach to")
	}
	s.mu.Lock()
	for id, t := range s.turns {
		if t.sessionID == sessionID {
			s.mu.Unlock()
			return Turn{SessionID: sessionID, MessageID: id}, nil // already followed
		}
	}
	s.mu.Unlock()
	agent := kagent.Ref{Namespace: namespace, Name: name}
	messageID := newID()
	s.sessions.Append(sessionID, agent.Tenant(), sessionlog.Record{MessageID: messageID, Type: TypeAttach, TaskID: taskID})
	return s.runTask(agent, sessionID, messageID, taskID, func(ctx context.Context) iter.Seq2[chat.Event, error] {
		return s.api.Subscribe(ctx, agent, taskID)
	}), nil
}

// TypeAttach and TypeReconnect are the session log records of spec 115.
const (
	TypeAttach    = "attach"
	TypeReconnect = "reconnect"
	TypeDetach    = "detach"
)

// Detach stops following a reply without cancelling it in kagent.
func (s *Service) Detach(messageID string) {
	s.mu.Lock()
	t := s.turns[messageID]
	if t != nil {
		t.detached = true
	}
	s.mu.Unlock()
	if t != nil {
		s.sessions.Append(t.sessionID, t.agent.Tenant(), sessionlog.Record{MessageID: messageID, Type: TypeDetach})
		t.cancel()
	}
}

// DetachAll detaches every reply, e.g. on a switch to another server.
func (s *Service) DetachAll() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.turns))
	for id := range s.turns {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.Detach(id)
	}
}

// RunningTurn is a reply the app is following.
type RunningTurn struct {
	MessageID string     `json:"messageId"`
	SessionID string     `json:"sessionId"`
	Agent     kagent.Ref `json:"agent"`
}

// Running lists the replies being followed, so the UI can mark their chats.
func (s *Service) Running() []RunningTurn {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []RunningTurn{}
	for id, t := range s.turns {
		out = append(out, RunningTurn{MessageID: id, SessionID: t.sessionID, Agent: t.agent})
	}
	return out
}

// reconnecting is the status line while a dropped stream is retried.
func reconnecting(n int) chat.Event {
	return chat.Event{Kind: chat.EventStatus, Text: fmt.Sprintf("Reconnecting… (%d)", n)}
}
