package watch

import (
	"context"
	"errors"
	"testing"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/kagent"
)

type fakeSource struct {
	runs map[string][]kagent.Execution
	down bool // Executions fails
}

var agent = kagent.Ref{Namespace: "kagent", Name: "chief-of-staff"}

func (f *fakeSource) Schedules(context.Context) ([]kagent.Schedule, error) {
	return []kagent.Schedule{{ID: "s1", Agent: agent, Name: "Morning schedule briefing"}}, nil
}
func (f *fakeSource) Executions(_ context.Context, id string, _ int) ([]kagent.Execution, error) {
	if f.down {
		return nil, errors.New("unavailable")
	}
	return f.runs[id], nil
}
func (f *fakeSource) History(context.Context, kagent.Ref, string) ([]chat.Message, error) {
	return []chat.Message{
		{Role: chat.RoleUser, Text: "prompt"},
		{Role: chat.RoleAgent, Text: "## Сьогодні\n- **09:00** Standup"},
	}, nil
}

func TestPollNotifiesOnlyNewFinishedRuns(t *testing.T) {
	src := &fakeSource{runs: map[string][]kagent.Execution{"s1": {{ID: "old", State: "SUCCEEDED"}}}}
	var got []Alert
	w := New(src, func(a Alert) { got = append(got, a) })
	ctx := context.Background()

	w.Poll(ctx) // seeds: old run is not replayed
	if len(got) != 0 {
		t.Fatalf("seed poll notified: %v", got)
	}

	src.runs["s1"] = append([]kagent.Execution{{ID: "running", State: "RUNNING"}, {ID: "new", State: "SUCCEEDED", SessionID: "sess"}}, src.runs["s1"]...)
	w.Poll(ctx)
	if len(got) != 1 || got[0].ID != "new" || got[0].Summary != "Сьогодні 09:00 Standup" || got[0].Agent != agent {
		t.Fatalf("got %+v", got)
	}

	src.runs["s1"][0] = kagent.Execution{ID: "running", State: "FAILED", Failure: "timeout"}
	w.Poll(ctx)
	w.Poll(ctx)
	if len(got) != 2 || got[1].Summary != "timeout" {
		t.Fatalf("got %+v", got)
	}
	if w.Unread() != 2 {
		t.Fatalf("unread = %d", w.Unread())
	}
	w.MarkRead("new")
	if w.Unread() != 1 {
		t.Fatalf("unread after mark = %d", w.Unread())
	}
}

func TestFailedSeedDoesNotReplayOldRuns(t *testing.T) {
	src := &fakeSource{runs: map[string][]kagent.Execution{"s1": {{ID: "old", State: "SUCCEEDED"}}}, down: true}
	var got []Alert
	w := New(src, func(a Alert) { got = append(got, a) })
	ctx := context.Background()

	w.Poll(ctx) // schedules listed, executions fail
	src.down = false
	w.Poll(ctx) // seeds s1 now
	if len(got) != 0 {
		t.Fatalf("old run replayed: %v", got)
	}
	src.runs["s1"] = append([]kagent.Execution{{ID: "new", State: "FAILED"}}, src.runs["s1"]...)
	w.Poll(ctx)
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("got %+v", got)
	}
}

func TestExcerpt(t *testing.T) {
	if got := Excerpt("# Title\n\n```go\ncode\n```\nbody text", 100); got != "Title code body text" {
		t.Fatalf("got %q", got)
	}
	if got := Excerpt("абвгдеє", 4); got != "абв…" {
		t.Fatalf("got %q", got)
	}
}

func TestResetSeedsAgainForAnotherServer(t *testing.T) {
	src := &fakeSource{runs: map[string][]kagent.Execution{"s1": {{ID: "a", State: "SUCCEEDED"}}}}
	var got []Alert
	w := New(src, func(a Alert) { got = append(got, a) })
	ctx := context.Background()
	w.Poll(ctx)
	src.runs["s1"] = append([]kagent.Execution{{ID: "b", State: "SUCCEEDED"}}, src.runs["s1"]...)
	w.Poll(ctx)
	if len(got) != 1 || w.Unread() != 1 {
		t.Fatalf("before reset: %+v", got)
	}

	w.Reset()
	if alerts, err := w.Alerts(); len(alerts) != 0 || err != nil {
		t.Fatalf("alerts after reset = %+v, %v", alerts, err)
	}
	// Another server, with its own finished runs: seeded, not replayed.
	src.runs["s1"] = []kagent.Execution{{ID: "x", State: "SUCCEEDED"}, {ID: "y", State: "FAILED"}}
	w.Poll(ctx)
	if len(got) != 1 {
		t.Fatalf("first poll after reset notified: %+v", got[1:])
	}
}
