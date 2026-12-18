package kagent

import (
	"context"
	"sort"
	"strings"
	"time"

	apiv1 "github.com/kagent-dev/kagent/go/api/gen/kagent/api/v1"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
)

// maxActors caps SubstrateActors; the dashboard shows "+N more" past it.
const maxActors = 1000

// SubstrateSummary is the platform-wide count of actors and workers.
// GetSubstrateSummary also returns actor templates with their runtime
// configuration, which may hold credentials; they are never copied here.
type SubstrateSummary struct {
	Actors        int64            `json:"actors"`
	RunningActors int64            `json:"runningActors"`
	Workers       int64            `json:"workers"`
	BusyWorkers   int64            `json:"busyWorkers"`
	States        map[string]int64 `json:"states"` // RUNNING, SUSPENDED, CRASHED, ...
	Pools         []string         `json:"pools"`  // "<namespace>/<name>"
	Error         string           `json:"error,omitempty"`
	ComputedAt    time.Time        `json:"computedAt"`
}

// SubstrateActor is one actor (a chat's sandbox, or a kagent-api sandbox).
type SubstrateActor struct {
	Name      string    `json:"name"`     // "session-<id>" for chats
	Atespace  string    `json:"atespace"` // the namespace, e.g. kagent
	Template  string    `json:"template"`
	State     string    `json:"state"`            // RESUMING, RUNNING, SUSPENDING, SUSPENDED, CRASHED, DELETING, REVERTING
	Worker    string    `json:"worker,omitempty"` // worker pod while assigned
	Pool      string    `json:"pool,omitempty"`
	Node      string    `json:"node,omitempty"`
	Crash     string    `json:"crash,omitempty"`
	CrashedAt time.Time `json:"crashedAt,omitzero"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// SubstrateWorker is one warm worker pod.
type SubstrateWorker struct {
	Name      string `json:"name"`
	Pool      string `json:"pool"`
	Pod       string `json:"pod"`
	Node      string `json:"node"`
	State     string `json:"state"` // ACTIVE, DRAINING, UNAVAILABLE
	Allocated Usage  `json:"allocated"`
	Capacity  Usage  `json:"capacity"`
}

// Usage is a worker's resources: allocated to actors, or its capacity.
type Usage struct {
	CPUMillis   int64 `json:"cpuMillis"`
	MemoryBytes int64 `json:"memoryBytes"`
	Actors      int32 `json:"actors"`
}

func actorState(s ateapi.ActorState) string {
	return strings.TrimPrefix(s.String(), "ACTOR_STATE_")
}

// SubstrateSummary returns the actor and worker counts.
func (c *Client) SubstrateSummary(ctx context.Context) (SubstrateSummary, error) {
	var out apiv1.GetSubstrateSummaryResponse
	if err := c.rpc().Unary(ctx, systemSvc+"GetSubstrateSummary", &apiv1.GetSubstrateSummaryRequest{}, &out); err != nil {
		return SubstrateSummary{}, err
	}
	s := SubstrateSummary{
		Actors: out.GetActorCount(), RunningActors: out.GetRunningActorCount(),
		Workers: out.GetWorkerCount(), BusyWorkers: out.GetBusyWorkerCount(),
		States: map[string]int64{}, Error: out.GetAteApiError(),
		ComputedAt: out.GetComputedAt().AsTime(),
	}
	for _, sc := range out.GetActorStatusCounts() {
		s.States[actorState(sc.GetState())] += sc.GetCount()
	}
	for _, p := range out.GetWorkerPools() {
		s.Pools = append(s.Pools, p.GetRef().GetNamespace()+"/"+p.GetRef().GetName())
	}
	return s, nil
}

// SubstrateActors lists actors, newest first, at most maxActors.
func (c *Client) SubstrateActors(ctx context.Context) ([]SubstrateActor, error) {
	var actors []SubstrateActor
	err := paginate(func(token string) (string, error) {
		var out apiv1.ListSubstrateActorsResponse
		err := c.rpc().Unary(ctx, systemSvc+"ListSubstrateActors", &apiv1.ListSubstrateActorsRequest{
			Page: &apiv1.PageRequest{Limit: pageLimit, PageToken: token},
		}, &out)
		for _, a := range out.GetActors() {
			md, st, wa := a.GetMetadata(), a.GetStatus(), a.GetStatus().GetWorkerAssignment()
			sa := SubstrateActor{
				Name: md.GetName(), Atespace: md.GetAtespace(), Template: a.GetActorTemplate().GetName(),
				State: actorState(st.GetState()), Worker: wa.GetWorkerPod(), Pool: wa.GetWorkerPool(),
				Node: st.GetAssignedNode(), Crash: st.GetCrash().GetMessage(),
				CreatedAt: md.GetCreateTime().AsTime(), UpdatedAt: md.GetUpdateTime().AsTime(),
			}
			if t := st.GetCrash().GetCrashTime(); t != nil {
				sa.CrashedAt = t.AsTime()
			}
			actors = append(actors, sa)
		}
		if len(actors) >= maxActors {
			return "", err
		}
		return out.GetPage().GetNextPageToken(), err
	})
	sort.SliceStable(actors, func(i, j int) bool { return actors[i].CreatedAt.After(actors[j].CreatedAt) })
	if len(actors) > maxActors {
		actors = actors[:maxActors]
	}
	return actors, err
}

// SubstrateWorkers lists the warm worker pods.
func (c *Client) SubstrateWorkers(ctx context.Context) ([]SubstrateWorker, error) {
	var workers []SubstrateWorker
	usage := func(r *ateapi.WorkerResources) Usage {
		return Usage{CPUMillis: r.GetCpuMillicores(), MemoryBytes: r.GetMemoryBytes(), Actors: r.GetActors()}
	}
	err := paginate(func(token string) (string, error) {
		var out apiv1.ListSubstrateWorkersResponse
		err := c.rpc().Unary(ctx, systemSvc+"ListSubstrateWorkers", &apiv1.ListSubstrateWorkersRequest{
			Page: &apiv1.PageRequest{Limit: pageLimit, PageToken: token},
		}, &out)
		for _, w := range out.GetWorkers() {
			workers = append(workers, SubstrateWorker{
				Name: w.GetMetadata().GetName(), Pool: w.GetWorkerPool(), Pod: w.GetWorkerPod(), Node: w.GetNodeName(),
				State:     strings.TrimPrefix(w.GetStatus().GetState().String(), "WORKER_STATE_"),
				Allocated: usage(w.GetStatus().GetAllocated()), Capacity: usage(w.GetStatus().GetCapacity()),
			})
		}
		return out.GetPage().GetNextPageToken(), err
	})
	sort.Slice(workers, func(i, j int) bool { return workers[i].Name < workers[j].Name })
	return workers, err
}
