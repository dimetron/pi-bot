package desktop

import (
	"context"
	"errors"
	"testing"

	"github.com/dimetron/pi-bot/internal/kagent"
)

type substrateAPI struct {
	API
	calls      int
	workersErr error
}

func (f *substrateAPI) Agents(context.Context) ([]kagent.Agent, error) {
	return []kagent.Agent{
		{Ref: kagent.Ref{Namespace: "kagent", Name: "pr-review"}},
		{Ref: kagent.Ref{Namespace: "kagent", Name: "pi-go"}},
	}, nil
}

func (f *substrateAPI) SubstrateSummary(context.Context) (kagent.SubstrateSummary, error) {
	f.calls++
	return kagent.SubstrateSummary{Actors: 4}, nil
}

func (f *substrateAPI) SubstrateActors(context.Context) ([]kagent.SubstrateActor, error) {
	return []kagent.SubstrateActor{
		{Name: "session-a", Atespace: "kagent", Template: "pi-go-271e2eed02cd", State: "RUNNING"},
		// Same prefix as pr-review, but another (deleted) agent: no link.
		{Name: "session-b", Atespace: "kagent", Template: "pr-review-fixture-0242411fc8ea"},
		{Name: "session-c", Atespace: "other", Template: "pi-go-271e2eed02cd"},
		{Name: "agent-computer", Atespace: "kagent", Template: "mcp-desktop-5f0c95fea622"},
	}, nil
}

func (f *substrateAPI) SubstrateWorkers(context.Context) ([]kagent.SubstrateWorker, error) {
	return nil, f.workersErr
}

func TestSubstrateJoinsActorsToAgentsAndChats(t *testing.T) {
	s := New(&substrateAPI{}, "", nil, func(string, any) {})
	s.titles["a"] = "Fix the build..."
	v := s.Substrate()

	a, b, c, sandbox := v.Actors[0], v.Actors[1], v.Actors[2], v.Actors[3]
	if a.Agent == nil || *a.Agent != (kagent.Ref{Namespace: "kagent", Name: "pi-go"}) || a.SessionID != "a" || a.Title != "Fix the build..." {
		t.Errorf("session-a = %+v", a)
	}
	if b.Agent != nil || b.SessionID != "b" {
		t.Errorf("session-b must not match pr-review: %+v", b)
	}
	if c.Agent != nil {
		t.Errorf("session-c is in another namespace: %+v", c)
	}
	if sandbox.Agent != nil || sandbox.SessionID != "" {
		t.Errorf("sandbox = %+v", sandbox)
	}
	if v.Workers == nil {
		t.Error("workers must be [] for the UI, not null")
	}
}

func TestSubstrateReportsEachSourceAndCaches(t *testing.T) {
	api := &substrateAPI{workersErr: errors.New("unavailable")}
	s := New(api, "", nil, func(string, any) {})
	v := s.Substrate()
	if v.Errors["workers"] != "unavailable" || v.Summary.Actors != 4 || len(v.Actors) != 4 {
		t.Errorf("a failing source must not hide the others: %+v", v)
	}
	s.Substrate()
	if api.calls != 1 {
		t.Errorf("second call within the TTL hit the API: %d calls", api.calls)
	}
}
