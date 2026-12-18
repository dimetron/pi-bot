package kagent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dimetron/pi-bot/internal/chat"
)

func TestSubscribeAttachesToTask(t *testing.T) {
	got, version := &a2apb.SubscribeToTaskRequest{}, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/"+a2aSvc+"SubscribeToTask" {
			t.Errorf("path = %s", r.URL.Path)
		}
		version = r.Header.Get("A2A-Version")
		body, _ := io.ReadAll(r.Body)
		if err := proto.Unmarshal(body[5:], got); err != nil {
			t.Error(err)
		}
		out, _ := proto.Marshal(&a2apb.StreamResponse{Payload: &a2apb.StreamResponse_StatusUpdate{StatusUpdate: &a2apb.TaskStatusUpdateEvent{
			TaskId: "t9", Status: &a2apb.TaskStatus{State: a2apb.TaskState_TASK_STATE_COMPLETED},
		}}})
		w.Write(grpcFrame(0, out))
		w.Write(grpcFrame(0x80, []byte("grpc-status: 0\r\n")))
	}))
	defer srv.Close()
	evs := drain(t, New(srv.URL, "").Subscribe(context.Background(), Ref{Namespace: "kagent", Name: "a"}, "t9"))
	if got.GetTenant() != "kagent/a" || got.GetId() != "t9" || version != "1.0" {
		t.Fatalf("request = %v, A2A-Version %q", got, version)
	}
	if len(evs) != 1 || evs[0].Kind != chat.EventCompleted {
		t.Fatalf("events = %+v", evs)
	}
}

func TestRunningTask(t *testing.T) {
	at := func(s int) *timestamppb.Timestamp { return timestamppb.New(time.Unix(int64(s), 0)) }
	task := func(id string, st a2apb.TaskState, ts int) *a2apb.Task {
		return &a2apb.Task{Id: id, Status: &a2apb.TaskStatus{State: st, Timestamp: at(ts)}}
	}
	for name, c := range map[string]struct {
		tasks []*a2apb.Task
		want  string
	}{
		"none":           {nil, ""},
		"all finished":   {[]*a2apb.Task{task("a", a2apb.TaskState_TASK_STATE_COMPLETED, 1), task("b", a2apb.TaskState_TASK_STATE_FAILED, 2)}, ""},
		"paused":         {[]*a2apb.Task{task("a", a2apb.TaskState_TASK_STATE_INPUT_REQUIRED, 1)}, ""},
		"working":        {[]*a2apb.Task{task("a", a2apb.TaskState_TASK_STATE_COMPLETED, 1), task("b", a2apb.TaskState_TASK_STATE_WORKING, 2)}, "b"},
		"newest running": {[]*a2apb.Task{task("old", a2apb.TaskState_TASK_STATE_SUBMITTED, 1), task("new", a2apb.TaskState_TASK_STATE_WORKING, 5)}, "new"},
	} {
		if got := running(c.tasks); got != c.want {
			t.Errorf("%s: running = %q, want %q", name, got, c.want)
		}
	}
}
