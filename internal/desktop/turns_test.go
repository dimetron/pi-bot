package desktop

import (
	"context"
	"errors"
	"iter"
	"sync"
	"testing"
	"time"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/grpcweb"
	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/watch"
)

// streamAPI scripts the streams of spec 115: each Send or Subscribe call
// takes the next script; a script ending in an error is a dropped stream.
type streamAPI struct {
	API
	mu         sync.Mutex
	scripts    [][]any // chat.Event or error
	sends      []string
	subscribes []string
	cancels    int
	block      chan struct{} // when set, a script ending in nil waits here
	transcript kagent.Transcript
	loads      int
	sessions   []kagent.Session
	agentLoads int
}

func (f *streamAPI) next() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.scripts) == 0 {
		return []any{chat.Event{Kind: chat.EventCompleted}}
	}
	s := f.scripts[0]
	f.scripts = f.scripts[1:]
	return s
}

func (f *streamAPI) play(ctx context.Context, script []any) iter.Seq2[chat.Event, error] {
	return func(yield func(chat.Event, error) bool) {
		for _, step := range script {
			switch v := step.(type) {
			case chat.Event:
				if !yield(v, nil) {
					return
				}
			case error:
				yield(chat.Event{}, v)
				return
			case nil:
				select {
				case <-f.block:
				case <-ctx.Done():
					yield(chat.Event{}, ctx.Err())
					return
				}
			}
		}
	}
}

func (f *streamAPI) Send(ctx context.Context, _ kagent.Ref, _, messageID, _ string) iter.Seq2[chat.Event, error] {
	f.mu.Lock()
	f.sends = append(f.sends, messageID)
	f.mu.Unlock()
	return f.play(ctx, f.next())
}

func (f *streamAPI) Subscribe(ctx context.Context, _ kagent.Ref, taskID string) iter.Seq2[chat.Event, error] {
	f.mu.Lock()
	f.subscribes = append(f.subscribes, taskID)
	f.mu.Unlock()
	return f.play(ctx, f.next())
}

func (f *streamAPI) Cancel(context.Context, kagent.Ref, string) error {
	f.mu.Lock()
	f.cancels++
	f.mu.Unlock()
	return nil
}

func (f *streamAPI) Transcript(context.Context, kagent.Ref, string) (kagent.Transcript, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	return f.transcript, nil
}

func (f *streamAPI) Sessions(context.Context, kagent.Ref) ([]kagent.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]kagent.Session(nil), f.sessions...), nil
}

func (f *streamAPI) Agents(context.Context) ([]kagent.Agent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.agentLoads++
	return []kagent.Agent{{Ref: kagent.Ref{Namespace: "kagent", Name: "a"}}}, nil
}

func (f *streamAPI) SetGroup(context.Context, kagent.Ref, string) error { return nil }

func fastReconnect(t *testing.T) {
	old := reconnectDelays
	reconnectDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { reconnectDelays = old })
}

func waitDone(t *testing.T, rec *recorder) []ChatUpdate {
	t.Helper()
	select {
	case <-rec.done:
	case <-time.After(3 * time.Second):
		t.Fatal("turn did not end")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return append([]ChatUpdate(nil), rec.ups...)
}

var unavailable = &grpcweb.Status{Code: 14, Message: "upstream connect error"}

func TestReconnectSubscribesOnceTaskIsKnown(t *testing.T) {
	fastReconnect(t)
	api := &streamAPI{scripts: [][]any{
		{chat.Event{Kind: chat.EventTask, TaskID: "t1"}, chat.Event{Kind: chat.EventDelta, PartID: "p", Text: "Hel"}, unavailable},
		{chat.Event{Kind: chat.EventDelta, PartID: "p", Text: "Hello"}, chat.Event{Kind: chat.EventCompleted}},
	}}
	rec := &recorder{done: make(chan struct{})}
	svc := New(api, "", watch.New(nil, nil), rec.emit)
	if _, err := svc.Send("kagent", "a", "s1", "hi"); err != nil {
		t.Fatal(err)
	}
	ups := waitDone(t, rec)
	last := ups[len(ups)-1]
	if last.Error != "" || last.Event.Kind != chat.EventCompleted {
		t.Fatalf("turn ended with %+v", last)
	}
	if len(api.sends) != 1 || len(api.subscribes) != 1 || api.subscribes[0] != "t1" {
		t.Fatalf("sends %v, subscribes %v", api.sends, api.subscribes)
	}
	var sawReconnect, sawText bool
	for _, u := range ups {
		sawReconnect = sawReconnect || u.Event.Kind == chat.EventStatus && u.Event.Text == "Reconnecting… (1)"
		sawText = sawText || u.Markdown == "Hello"
	}
	if !sawReconnect || !sawText {
		t.Fatalf("reconnect status %v, continued text %v: %+v", sawReconnect, sawText, ups)
	}
}

func TestReconnectBeforeTaskResendsSameMessage(t *testing.T) {
	fastReconnect(t)
	api := &streamAPI{scripts: [][]any{
		{errors.New(`grpcweb: lf.a2a.v1.A2AService/SendStreamingMessage: HTTP 502: bad gateway`)},
		{chat.Event{Kind: chat.EventTask, TaskID: "t1"}, chat.Event{Kind: chat.EventCompleted}},
	}}
	rec := &recorder{done: make(chan struct{})}
	svc := New(api, "", watch.New(nil, nil), rec.emit)
	turn, _ := svc.Send("kagent", "a", "s1", "hi")
	waitDone(t, rec)
	if len(api.sends) != 2 || api.sends[0] != turn.MessageID || api.sends[1] != turn.MessageID {
		t.Fatalf("sends = %v, want the same message id twice", api.sends)
	}
}

func TestNonRetryableErrorEndsTurn(t *testing.T) {
	fastReconnect(t)
	api := &streamAPI{scripts: [][]any{{&grpcweb.Status{Code: 7, Message: "permission denied"}}}}
	rec := &recorder{done: make(chan struct{})}
	svc := New(api, "", watch.New(nil, nil), rec.emit)
	svc.Send("kagent", "a", "s1", "hi")
	ups := waitDone(t, rec)
	if last := ups[len(ups)-1]; last.Error == "" || len(api.sends) != 1 {
		t.Fatalf("last %+v, sends %d", last, len(api.sends))
	}
}

func TestReconnectGivesUp(t *testing.T) {
	fastReconnect(t)
	api := &streamAPI{scripts: [][]any{{unavailable}, {unavailable}, {unavailable}, {unavailable}, {unavailable}}}
	rec := &recorder{done: make(chan struct{})}
	svc := New(api, "", watch.New(nil, nil), rec.emit)
	svc.Send("kagent", "a", "s1", "hi")
	ups := waitDone(t, rec)
	if last := ups[len(ups)-1]; last.Error == "" || len(api.sends) != 4 { // first try + 3 retries
		t.Fatalf("last %+v, sends %d", last, len(api.sends))
	}
}

func TestDetachKeepsTaskRunning(t *testing.T) {
	api := &streamAPI{block: make(chan struct{}), scripts: [][]any{{chat.Event{Kind: chat.EventTask, TaskID: "t1"}, nil}}}
	rec := &recorder{done: make(chan struct{})}
	svc := New(api, "", watch.New(nil, nil), rec.emit)
	turn, _ := svc.Send("kagent", "a", "s1", "hi")
	for deadline := time.Now().Add(2 * time.Second); len(svc.Running()) == 0 || svc.taskOf(turn.MessageID) == ""; {
		if time.Now().After(deadline) {
			t.Fatal("turn never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if r := svc.Running(); len(r) != 1 || r[0].SessionID != "s1" {
		t.Fatalf("running = %+v", r)
	}
	svc.DetachAll()
	ups := waitDone(t, rec)
	if last := ups[len(ups)-1]; !last.Detached || last.Error != "" {
		t.Fatalf("last = %+v", last)
	}
	if api.cancels != 0 {
		t.Fatal("detaching must not cancel the task in kagent")
	}
	for deadline := time.Now().Add(time.Second); len(svc.Running()) != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a detached turn must leave Running")
		}
	}
}

func (s *Service) taskOf(messageID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.turns[messageID]; t != nil {
		return t.taskID
	}
	return ""
}

func TestAttachSubscribes(t *testing.T) {
	api := &streamAPI{scripts: [][]any{{chat.Event{Kind: chat.EventDelta, PartID: "p", Text: "done"}, chat.Event{Kind: chat.EventCompleted}}}}
	rec := &recorder{done: make(chan struct{})}
	svc := New(api, "", watch.New(nil, nil), rec.emit)
	turn, err := svc.Attach("kagent", "a", "s1", "t7")
	if err != nil || turn.SessionID != "s1" {
		t.Fatalf("attach = %+v, %v", turn, err)
	}
	waitDone(t, rec)
	if len(api.subscribes) != 1 || api.subscribes[0] != "t7" || len(api.sends) != 0 {
		t.Fatalf("subscribes %v, sends %v", api.subscribes, api.sends)
	}
	if _, err := svc.Attach("kagent", "a", "s1", ""); err == nil {
		t.Fatal("attach without a task must fail")
	}
}

func TestHistoryCache(t *testing.T) {
	at := time.Unix(100, 0)
	api := &streamAPI{sessions: []kagent.Session{{ID: "s1", Name: "chat", UpdatedAt: at}}, transcript: kagent.Transcript{Messages: []chat.Message{{ID: "m", Role: chat.RoleUser, Text: "hi"}}}}
	svc := New(api, "", watch.New(nil, nil), func(string, any) {})
	if _, err := svc.Sessions("kagent", "a"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if v, err := svc.History("kagent", "a", "s1"); err != nil || len(v.Messages) != 1 {
			t.Fatalf("history = %+v, %v", v, err)
		}
	}
	if api.loads != 1 {
		t.Fatalf("loads = %d, want 1 (cached)", api.loads)
	}
	// kagent reports a newer updatedAt: load again.
	api.sessions[0].UpdatedAt = at.Add(time.Minute)
	svc.Sessions("kagent", "a")
	svc.History("kagent", "a", "s1")
	if api.loads != 2 {
		t.Fatalf("loads = %d after a change, want 2", api.loads)
	}
	// A turn on the chat drops its copy.
	rec := &recorder{done: make(chan struct{})}
	svc.emit = rec.emit
	svc.Send("kagent", "a", "s1", "again")
	waitDone(t, rec)
	for deadline := time.Now().Add(time.Second); svc.following("s1"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("turn still listed")
		}
	}
	svc.History("kagent", "a", "s1")
	if api.loads != 3 {
		t.Fatalf("loads = %d after a turn, want 3", api.loads)
	}
	// A running task is never cached, and History reports it.
	api.transcript.Running = "t9"
	svc.forgetHistory("s1")
	for range 2 {
		if v, _ := svc.History("kagent", "a", "s1"); v.Running != "t9" {
			t.Fatalf("running = %q", v.Running)
		}
	}
	if api.loads != 5 {
		t.Fatalf("loads = %d, want 5 (running chats are not cached)", api.loads)
	}
}

func TestAgentsCache(t *testing.T) {
	api := &streamAPI{}
	svc := New(api, "", watch.New(nil, nil), func(string, any) {})
	svc.Agents()
	svc.Agents()
	if api.agentLoads != 1 {
		t.Fatalf("loads = %d, want 1", api.agentLoads)
	}
	svc.MoveAgent("kagent", "a", "ops")
	svc.Agents()
	if api.agentLoads != 2 {
		t.Fatalf("loads = %d after a move, want 2", api.agentLoads)
	}
	svc.cache.mu.Lock()
	svc.cache.agentAt = time.Now().Add(-agentsTTL - time.Second)
	svc.cache.mu.Unlock()
	svc.Agents()
	if api.agentLoads != 3 {
		t.Fatalf("loads = %d after the TTL, want 3", api.agentLoads)
	}
}

func TestRetryable(t *testing.T) {
	for err, want := range map[error]bool{
		&grpcweb.Status{Code: 14}: true,
		&grpcweb.Status{Code: 13}: true,
		&grpcweb.Status{Code: 12, Message: "input was not accepted; the runtime is recovering from a crash"}: true,
		&grpcweb.Status{Code: 12, Message: "conflict"}:                                                       false,
		&grpcweb.Status{Code: 7}:                                    false,
		errors.New("grpcweb: x: HTTP 503: unavailable"):             true,
		errors.New("grpcweb: x: HTTP 404: not found"):               false,
		errors.New("kagent: chat ended without a final task state"): true,
		errors.New("unexpected EOF"):                                true,
		context.Canceled:                                            false,
		errors.New("something else"):                                false,
	} {
		if got := retryable(err); got != want {
			t.Errorf("retryable(%v) = %v, want %v", err, got, want)
		}
	}
}
