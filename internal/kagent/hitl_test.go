package kagent

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	"google.golang.org/protobuf/proto"

	"github.com/dimetron/pi-bot/internal/chat"
)

func grpcFrame(flag byte, payload []byte) []byte {
	b := make([]byte, 5+len(payload))
	b[0] = flag
	binary.BigEndian.PutUint32(b[1:5], uint32(len(payload)))
	copy(b[5:], payload)
	return b
}

// a2aServer answers every SendStreamingMessage with a completed status and
// records the request's A2A headers.
func a2aServer(t *testing.T) (*Client, *a2apb.SendMessageRequest, *string, *string) {
	t.Helper()
	got, ext, version := &a2apb.SendMessageRequest{}, new(string), new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/"+a2aSvc+"SendStreamingMessage" {
			t.Errorf("path = %s", r.URL.Path)
		}
		*ext = r.Header.Get("A2A-Extensions")
		*version = r.Header.Get("A2A-Version")
		body, _ := io.ReadAll(r.Body)
		if err := proto.Unmarshal(body[5:], got); err != nil {
			t.Error(err)
		}
		out, _ := proto.Marshal(&a2apb.StreamResponse{Payload: &a2apb.StreamResponse_StatusUpdate{StatusUpdate: &a2apb.TaskStatusUpdateEvent{
			TaskId: "t1", Status: &a2apb.TaskStatus{State: a2apb.TaskState_TASK_STATE_COMPLETED},
		}}})
		w.Write(grpcFrame(0, out))
		w.Write(grpcFrame(0x80, []byte("grpc-status: 0\r\n")))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, ""), got, ext, version
}

func drain(t *testing.T, events func(func(chat.Event, error) bool)) []chat.Event {
	t.Helper()
	var out []chat.Event
	for ev, err := range events {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
	}
	return out
}

func TestSendRequestsHITLExtension(t *testing.T) {
	c, _, ext, version := a2aServer(t)
	drain(t, c.Send(context.Background(), Ref{Namespace: "kagent", Name: "a"}, "s1", "m1", "hi"))
	if *ext != chat.HITLExtensionURI || *version != "1.0" {
		t.Fatalf("A2A-Extensions = %q, A2A-Version = %q", *ext, *version)
	}
}

func TestRespondSendsDeclaredPayloadOnTask(t *testing.T) {
	c, got, ext, version := a2aServer(t)
	r := chat.Response{Kind: chat.PauseApproval, Approvals: []chat.Approval{{ID: "d1", Reason: "no"}}, Names: map[string]string{"d1": "delete_file"}}
	evs := drain(t, c.Respond(context.Background(), Ref{Namespace: "kagent", Name: "a"}, "s1", "t1", "m2", r))
	if len(evs) != 1 || evs[0].Kind != chat.EventCompleted || *ext != chat.HITLExtensionURI || *version != "1.0" {
		t.Fatalf("events = %+v, A2A-Extensions = %q, A2A-Version = %q", evs, *ext, *version)
	}
	m := got.GetMessage()
	if got.GetTenant() != "kagent/a" || m.GetTaskId() != "t1" || m.GetContextId() != "s1" || m.GetMessageId() != "m2" {
		t.Fatalf("message = %v", m)
	}
	if len(m.GetExtensions()) != 1 || m.GetExtensions()[0] != chat.HITLExtensionURI {
		t.Fatalf("extensions = %v", m.GetExtensions())
	}
	pl := m.GetMetadata().GetFields()[chat.HITLExtensionURI].GetStructValue().GetFields()
	if pl["type"].GetStringValue() != "tool_approval_response" || len(pl["approvals"].GetListValue().GetValues()) != 1 {
		t.Fatalf("payload = %v", pl)
	}
	if txt := chat.Text(m.GetParts()); txt != "Denied delete_file: no" {
		t.Fatalf("text = %q", txt)
	}
}

func TestRespondRejectsIncompleteAnswer(t *testing.T) {
	c := New("http://127.0.0.1:1", "") // never dialled
	for _, tc := range []struct {
		task string
		r    chat.Response
	}{
		{"t1", chat.Response{Kind: chat.PauseQuestion, RequestID: "q1"}},
		{"", chat.Response{Kind: chat.PauseQuestion, RequestID: "q1", Answers: [][]string{{"x"}}}},
	} {
		for _, err := range c.Respond(context.Background(), Ref{}, "s1", tc.task, "m", tc.r) {
			if err == nil {
				t.Fatalf("%+v: no error", tc)
			}
		}
	}
}
