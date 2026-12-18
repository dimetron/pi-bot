package chat

import (
	"testing"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
)

// pausedStatus is an input-required status as kagent sends it when the
// client requested the HITL extension: prose plus the payload in metadata.
func pausedStatus(payload map[string]any) *a2apb.TaskStatus {
	return &a2apb.TaskStatus{State: a2apb.TaskState_TASK_STATE_INPUT_REQUIRED, Message: &a2apb.Message{
		Role: a2apb.Role_ROLE_AGENT, Parts: []*a2apb.Part{text("Approval is required for tool(s): delete_file")},
		Extensions: []string{HITLExtensionURI}, Metadata: meta(map[string]any{HITLExtensionURI: payload}),
	}}
}

func statusUpdate(s *a2apb.TaskStatus) *a2apb.StreamResponse {
	return &a2apb.StreamResponse{Payload: &a2apb.StreamResponse_StatusUpdate{StatusUpdate: &a2apb.TaskStatusUpdateEvent{TaskId: "t1", ContextId: "c1", Status: s}}}
}

func TestMapToolApprovalPause(t *testing.T) {
	ev := Map(statusUpdate(pausedStatus(map[string]any{
		"type": "tool_approval_request", "hint": "Deleting needs approval",
		"tools": []any{map[string]any{"id": "d1", "call_id": "call_9", "name": "mcp__fs__delete_file", "args": map[string]any{"path": "/data/x"}}},
	})))
	if len(ev) != 1 || ev[0].Kind != EventInputRequired || ev[0].TaskID != "t1" || ev[0].Pause == nil {
		t.Fatalf("events = %+v", ev)
	}
	p := ev[0].Pause
	if p.Kind != PauseApproval || p.TaskID != "t1" || p.Hint != "Deleting needs approval" || len(p.Tools) != 1 {
		t.Fatalf("pause = %+v", p)
	}
	if tl := p.Tools[0]; tl.ID != "d1" || tl.CallID != "call_9" || tl.Name != "delete_file" || tl.Server != "fs" || tl.Summary != "/data/x" {
		t.Fatalf("tool = %+v", tl)
	}
}

func TestMapNestedApprovalUsesSubagentCalls(t *testing.T) {
	ev := Map(statusUpdate(pausedStatus(map[string]any{
		"type":   "tool_approval_request",
		"tools":  []any{map[string]any{"id": "parent", "name": "helper"}},
		"nested": map[string]any{"subagent_name": "helper", "tools": []any{map[string]any{"id": "n1", "name": "restart_pod"}}},
	})))
	p := ev[0].Pause
	if p == nil || p.Subagent != "helper" || len(p.Tools) != 1 || p.Tools[0].ID != "n1" {
		t.Fatalf("pause = %+v", p)
	}
}

func TestMapAskUserPause(t *testing.T) {
	ev := Map(statusUpdate(pausedStatus(map[string]any{
		"type": "ask_user_request", "id": "q1",
		"questions": []any{map[string]any{"question": "Which region?", "choices": []any{"eu", "us"}, "multiple": false}},
	})))
	p := ev[0].Pause
	if p == nil || p.Kind != PauseQuestion || p.RequestID != "q1" || len(p.Questions) != 1 || p.Questions[0].Choices[1] != "us" {
		t.Fatalf("pause = %+v", p)
	}
}

func TestPauseWithoutPayloadStaysText(t *testing.T) {
	for _, payload := range []map[string]any{nil, {"type": "something_else"}, {"type": "tool_approval_request", "tools": []any{}}} {
		s := pausedStatus(payload)
		if payload == nil {
			s.Message.Metadata = nil
		}
		ev := Map(statusUpdate(s))
		if len(ev) != 1 || ev[0].Pause != nil || ev[0].Text == "" {
			t.Fatalf("payload %v: events = %+v", payload, ev)
		}
	}
}

func TestHistoryAppendsPendingPause(t *testing.T) {
	asked := pausedStatus(map[string]any{"type": "ask_user_request", "id": "q1", "questions": []any{map[string]any{"question": "Name?"}}})
	tasks := []*a2apb.Task{
		{Id: "t1", Status: asked, History: []*a2apb.Message{{MessageId: "u1", Role: a2apb.Role_ROLE_USER, Parts: []*a2apb.Part{text("hi")}}}},
		{Id: "t0", Status: &a2apb.TaskStatus{State: a2apb.TaskState_TASK_STATE_COMPLETED}},
	}
	msgs := History(tasks)
	last := msgs[len(msgs)-1]
	if last.Role != RolePause || last.Pause == nil || last.Pause.TaskID != "t1" || last.Pause.RequestID != "q1" {
		t.Fatalf("messages = %+v", msgs)
	}
	for _, m := range msgs[:len(msgs)-1] {
		if m.Role == RolePause {
			t.Fatalf("unexpected pause: %+v", m)
		}
	}
}

func TestResponseValidatePayloadText(t *testing.T) {
	ok := Response{Kind: PauseApproval, Names: map[string]string{"a": "read_file", "b": "delete_file"},
		Approvals: []Approval{{ID: "a", Approved: true}, {ID: "b", Reason: "out of scope"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := ok.Text(); got != "Allowed read_file. Denied delete_file: out of scope" {
		t.Fatalf("text = %q", got)
	}
	pl, err := ok.Payload()
	if err != nil {
		t.Fatal(err)
	}
	approvals := pl.GetFields()["approvals"].GetListValue().GetValues()
	if pl.GetFields()["type"].GetStringValue() != "tool_approval_response" || len(approvals) != 2 ||
		approvals[1].GetStructValue().GetFields()["rejection_reason"].GetStringValue() != "out of scope" {
		t.Fatalf("payload = %v", pl)
	}

	q := Response{Kind: PauseQuestion, RequestID: "q1", Answers: [][]string{{"eu"}, {"a", "b"}}}
	if err := q.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := q.Text(); got != "eu; a, b" {
		t.Fatalf("text = %q", got)
	}
	qp, _ := q.Payload()
	if qp.GetFields()["id"].GetStringValue() != "q1" || len(qp.GetFields()["answers"].GetListValue().GetValues()) != 2 {
		t.Fatalf("payload = %v", qp)
	}

	for _, bad := range []Response{
		{Kind: PauseApproval},
		{Kind: PauseApproval, Approvals: []Approval{{ID: "a", Approved: true}, {ID: "a"}}},
		{Kind: PauseApproval, Approvals: []Approval{{ID: "a", Approved: true, Reason: "x"}}},
		{Kind: PauseQuestion, RequestID: "q1", Answers: [][]string{{" "}}},
		{Kind: PauseQuestion, Answers: [][]string{{"x"}}},
		{Kind: "other"},
	} {
		if bad.Validate() == nil {
			t.Errorf("expected error for %+v", bad)
		}
	}
}
