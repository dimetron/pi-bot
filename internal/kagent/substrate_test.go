package kagent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apiv1 "github.com/kagent-dev/kagent/go/api/gen/kagent/api/v1"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// substrateServer answers the three SystemService Substrate calls. Actors
// come in two pages.
func substrateServer(t *testing.T) *Client {
	t.Helper()
	t0 := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	actor := func(name string, state ateapi.ActorState, created time.Time) *ateapi.Actor {
		return &ateapi.Actor{
			Metadata:      &ateapi.ResourceMetadata{Atespace: "kagent", Name: name, CreateTime: timestamppb.New(created)},
			ActorTemplate: &ateapi.ObjectRef{Atespace: "kagent", Name: "pi-go-abc"},
			Status:        &ateapi.ActorStatus{State: state},
		}
	}
	running := actor("session-new", ateapi.ActorState_ACTOR_STATE_RUNNING, t0.Add(time.Hour))
	running.Status.WorkerAssignment = &ateapi.WorkerAssignment{WorkerPod: "worker-2", WorkerPool: "kagent/default"}
	crashed := actor("session-old", ateapi.ActorState_ACTOR_STATE_CRASHED, t0)
	crashed.Status.Crash = &ateapi.ActorCrash{Message: "OOMKilled", CrashTime: timestamppb.New(t0.Add(time.Minute))}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var out proto.Message
		switch strings.TrimPrefix(r.URL.Path, "/api/"+systemSvc) {
		case "GetSubstrateSummary":
			out = &apiv1.GetSubstrateSummaryResponse{
				ActorCount: 2, RunningActorCount: 1, WorkerCount: 3, BusyWorkerCount: 1,
				ActorStatusCounts: []*apiv1.SubstrateActorStatusCount{
					{State: ateapi.ActorState_ACTOR_STATE_RUNNING, Count: 1},
					{State: ateapi.ActorState_ACTOR_STATE_CRASHED, Count: 1},
				},
				WorkerPools:    []*apiv1.SubstrateWorkerPool{{Ref: &apiv1.ResourceReference{Namespace: "kagent", Name: "default"}}},
				ActorTemplates: []*ateapi.ActorTemplate{{Metadata: &ateapi.ResourceMetadata{Name: "secret-template-marker"}}},
			}
		case "ListSubstrateActors":
			var in apiv1.ListSubstrateActorsRequest
			if err := proto.Unmarshal(body[5:], &in); err != nil {
				t.Error(err)
			}
			if in.GetPage().GetPageToken() == "" {
				out = &apiv1.ListSubstrateActorsResponse{Actors: []*ateapi.Actor{crashed}, Page: &apiv1.PageResponse{NextPageToken: "p2"}}
			} else {
				out = &apiv1.ListSubstrateActorsResponse{Actors: []*ateapi.Actor{running}}
			}
		case "ListSubstrateWorkers":
			out = &apiv1.ListSubstrateWorkersResponse{Workers: []*ateapi.Worker{{
				Metadata: &ateapi.ResourceMetadata{Name: "worker-2"}, WorkerPool: "default", WorkerPod: "worker-2-pod",
				Status: &ateapi.WorkerStatus{
					State:     ateapi.WorkerState_WORKER_STATE_ACTIVE,
					Allocated: &ateapi.WorkerResources{CpuMillicores: 500, MemoryBytes: 1 << 30, Actors: 1},
					Capacity:  &ateapi.WorkerResources{CpuMillicores: 2000, MemoryBytes: 3 << 30, Actors: 4},
				},
			}}}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			return
		}
		b, _ := proto.Marshal(out)
		w.Write(grpcFrame(0, b))
		w.Write(grpcFrame(0x80, []byte("grpc-status: 0\r\n")))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "")
}

func TestSubstrateSummary(t *testing.T) {
	s, err := substrateServer(t).SubstrateSummary(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Actors != 2 || s.RunningActors != 1 || s.Workers != 3 || s.BusyWorkers != 1 {
		t.Errorf("counts = %+v", s)
	}
	if s.States["RUNNING"] != 1 || s.States["CRASHED"] != 1 {
		t.Errorf("states = %v", s.States)
	}
	if len(s.Pools) != 1 || s.Pools[0] != "kagent/default" {
		t.Errorf("pools = %v", s.Pools)
	}
	// Actor templates may carry credentials in their runtime config; none of
	// it may reach the struct the webview gets.
	j, _ := json.Marshal(s)
	if strings.Contains(string(j), "secret-template-marker") {
		t.Errorf("actor template leaked: %s", j)
	}
}

func TestSubstrateActorsPagesAndSortsNewestFirst(t *testing.T) {
	actors, err := substrateServer(t).SubstrateActors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(actors) != 2 {
		t.Fatalf("got %d actors, want 2 across both pages", len(actors))
	}
	a, b := actors[0], actors[1]
	if a.Name != "session-new" || a.State != "RUNNING" || a.Worker != "worker-2" || a.Pool != "kagent/default" {
		t.Errorf("first = %+v", a)
	}
	if b.Name != "session-old" || b.State != "CRASHED" || b.Crash != "OOMKilled" || b.CrashedAt.IsZero() {
		t.Errorf("second = %+v", b)
	}
}

func TestSubstrateWorkers(t *testing.T) {
	ws, err := substrateServer(t).SubstrateWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := SubstrateWorker{
		Name: "worker-2", Pool: "default", Pod: "worker-2-pod", State: "ACTIVE",
		Allocated: Usage{CPUMillis: 500, MemoryBytes: 1 << 30, Actors: 1},
		Capacity:  Usage{CPUMillis: 2000, MemoryBytes: 3 << 30, Actors: 4},
	}
	if len(ws) != 1 || ws[0] != want {
		t.Errorf("workers = %+v", ws)
	}
}
