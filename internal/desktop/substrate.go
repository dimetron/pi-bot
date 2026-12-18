package desktop

import (
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dimetron/pi-bot/internal/kagent"
)

// substrateTTL keeps two windows (or a quick tab switch) from doubling the
// load on the controller (spec 112 §4.1).
const substrateTTL = 5 * time.Second

// SubstrateView is the Dashboards tab's Substrate page. Each source fails on
// its own: its error goes in Errors and the other cards still render.
type SubstrateView struct {
	Summary   kagent.SubstrateSummary  `json:"summary"`
	Actors    []ActorView              `json:"actors"`
	Workers   []kagent.SubstrateWorker `json:"workers"`
	Errors    map[string]string        `json:"errors"` // "summary", "actors", "workers", "agents"
	UpdatedAt time.Time                `json:"updatedAt"`
}

// ActorView is an actor joined with the agent and chat it runs, when known.
type ActorView struct {
	kagent.SubstrateActor
	Agent     *kagent.Ref `json:"agent,omitempty"`
	SessionID string      `json:"sessionId,omitempty"`
	Title     string      `json:"title,omitempty"` // chat title, if the app has seen it
}

// templateRevision is the suffix kagent puts on an agent's actor template,
// "<agent>-<12 hex>" (observed on the live controller, not an API contract).
var templateRevision = regexp.MustCompile(`-[0-9a-f]{12}$`)

// Substrate returns actors, workers and counts, joined with the app's agents.
func (s *Service) Substrate() SubstrateView {
	s.substrateMu.Lock()
	defer s.substrateMu.Unlock()
	if v := s.substrate; v != nil && time.Since(v.UpdatedAt) < substrateTTL {
		return *v
	}
	ctx, cancel := timeout()
	defer cancel()

	v := SubstrateView{Errors: map[string]string{}}
	var agents []kagent.Agent
	var errs [4]error
	var wg sync.WaitGroup
	wg.Go(func() { v.Summary, errs[0] = s.api.SubstrateSummary(ctx) })
	wg.Go(func() {
		var actors []kagent.SubstrateActor
		actors, errs[1] = s.api.SubstrateActors(ctx)
		v.Actors = make([]ActorView, len(actors))
		for i, a := range actors {
			v.Actors[i] = ActorView{SubstrateActor: a}
		}
	})
	wg.Go(func() { v.Workers, errs[2] = list(s.api.SubstrateWorkers(ctx)) })
	wg.Go(func() { agents, errs[3] = s.api.Agents(ctx) })
	wg.Wait()
	for i, name := range []string{"summary", "actors", "workers", "agents"} {
		if errs[i] != nil {
			v.Errors[name] = errs[i].Error()
		}
	}
	s.joinActors(v.Actors, agents)
	v.UpdatedAt = time.Now()
	s.substrate = &v
	return v
}

// joinActors links each chat actor ("session-<id>") to its agent, by the
// actor template, and to the chat title when the app already knows it.
// Actors that match no agent (sandboxes, deleted agents) stay unlinked.
func (s *Service) joinActors(actors []ActorView, agents []kagent.Agent) {
	byName := map[kagent.Ref]bool{}
	for _, a := range agents {
		byName[a.Ref] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range actors {
		a := &actors[i]
		id, ok := strings.CutPrefix(a.Name, "session-")
		if !ok {
			continue
		}
		a.SessionID = id
		a.Title = s.titles[id]
		if !templateRevision.MatchString(a.Template) {
			continue
		}
		ref := kagent.Ref{Namespace: a.Atespace, Name: templateRevision.ReplaceAllString(a.Template, "")}
		if byName[ref] {
			a.Agent = &ref
		}
	}
}
