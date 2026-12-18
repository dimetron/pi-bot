package chat

import (
	"strings"
	"testing"
	"time"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func text(s string) *a2apb.Part { return &a2apb.Part{Content: &a2apb.Part_Text{Text: s}} }

func meta(kv map[string]any) *structpb.Struct {
	s, _ := structpb.NewStruct(kv)
	return s
}

// dataPart builds a tool part exactly as the kagent stream carries it.
func dataPart(kind string, data map[string]any) *a2apb.Part {
	v, _ := structpb.NewValue(data)
	return &a2apb.Part{Content: &a2apb.Part_Data{Data: v}, Metadata: meta(map[string]any{partTypeKey: kind})}
}

func bashCall() *a2apb.Part {
	return dataPart("function_call", map[string]any{"id": "call_1", "name": "Bash",
		"args": map[string]any{"command": "echo hi && uname -m", "description": "Print greeting and arch"}})
}

func bashResult() *a2apb.Part {
	return dataPart("function_response", map[string]any{"id": "call_1", "name": "Bash", "response": map[string]any{"result": "hi\naarch64"}})
}

func TestMapArtifactDeltaWithAuthor(t *testing.T) {
	ev := Map(&a2apb.StreamResponse{Payload: &a2apb.StreamResponse_ArtifactUpdate{ArtifactUpdate: &a2apb.TaskArtifactUpdateEvent{
		Artifact: &a2apb.Artifact{ArtifactId: "a1", Parts: []*a2apb.Part{text("hi")}, Metadata: meta(map[string]any{AuthorKey: " critic "})},
		Append:   true,
	}}})
	if len(ev) != 1 || ev[0].Kind != EventDelta || ev[0].Author != "critic" || !ev[0].Append || ev[0].PartID != "a1" {
		t.Fatalf("got %+v", ev)
	}
}

func TestMapToolCallAndResult(t *testing.T) {
	art := func(id string, p *a2apb.Part) *a2apb.StreamResponse {
		return &a2apb.StreamResponse{Payload: &a2apb.StreamResponse_ArtifactUpdate{ArtifactUpdate: &a2apb.TaskArtifactUpdateEvent{
			Artifact: &a2apb.Artifact{ArtifactId: id, Parts: []*a2apb.Part{p}}, LastChunk: true,
		}}}
	}
	call := Map(art("a1", bashCall()))
	if len(call) != 1 || call[0].Kind != EventTool || call[0].Tool == nil {
		t.Fatalf("call = %+v", call)
	}
	if tl := call[0].Tool; tl.CallID != "call_1" || tl.Name != "Bash" || tl.Done || !strings.Contains(tl.Args, `"command": "echo hi && uname -m"`) || tl.Summary != "Print greeting and arch" {
		t.Fatalf("call tool = %+v", tl)
	}
	res := Map(art("a2", bashResult()))
	if len(res) != 1 || res[0].Tool == nil || !res[0].Tool.Done || res[0].Tool.Result != "hi\naarch64" || res[0].Tool.IsError {
		t.Fatalf("result = %+v", res)
	}
}

func TestToolsResultShapes(t *testing.T) {
	cases := map[string]struct {
		response map[string]any
		want     string
		isErr    bool
	}{
		"mcp content": {map[string]any{"result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "a"}, map[string]any{"type": "text", "text": "b"}}}}, "a\nb", false},
		"error flag":  {map[string]any{"result": "boom", "isError": true}, "boom", true},
		"error field": {map[string]any{"error": "denied"}, "denied", true},
		"plain json":  {map[string]any{"count": 2.0}, "{\n  \"count\": 2\n}", false},
	}
	for name, c := range cases {
		tools := Tools([]*a2apb.Part{dataPart("function_response", map[string]any{"id": "x", "name": "t", "response": c.response})})
		if len(tools) != 1 || tools[0].Result != c.want || tools[0].IsError != c.isErr {
			t.Errorf("%s: got %+v", name, tools)
		}
	}
	internal := Tools([]*a2apb.Part{dataPart("function_call", map[string]any{"id": "x", "name": "adk_request_confirmation"})})
	if len(internal) != 0 {
		t.Errorf("internal calls must be hidden: %+v", internal)
	}
	if Text([]*a2apb.Part{bashCall()}) != "" {
		t.Error("tool parts must not leak into text")
	}
}

func TestHistoryPairsToolCallsWithResults(t *testing.T) {
	at := timestamppb.New(time.Unix(100, 0))
	msgs := History([]*a2apb.Task{{
		Id: "t1", Status: &a2apb.TaskStatus{Timestamp: at},
		History: []*a2apb.Message{{Role: a2apb.Role_ROLE_USER, MessageId: "u1", Parts: []*a2apb.Part{text("run it")}}},
		Artifacts: []*a2apb.Artifact{
			{ArtifactId: "a1", Parts: []*a2apb.Part{bashCall()}},
			{ArtifactId: "a2", Parts: []*a2apb.Part{bashResult()}},
			{ArtifactId: "a3", Parts: []*a2apb.Part{text("done: "), text("aarch64")}},
		},
	}})
	if len(msgs) != 3 || msgs[0].Role != RoleUser || msgs[1].Role != RoleTool || msgs[2].Text != "done: aarch64" {
		t.Fatalf("msgs = %+v", msgs)
	}
	if tl := msgs[1].Tool; tl == nil || !tl.Done || tl.Result != "hi\naarch64" || tl.Name != "Bash" {
		t.Fatalf("tool = %+v", msgs[1].Tool)
	}
}

func TestMapTaskPrefersArtifactsOverHistory(t *testing.T) {
	ev := Map(&a2apb.StreamResponse{Payload: &a2apb.StreamResponse_Task{Task: &a2apb.Task{
		Id: "t1", ContextId: "c1",
		History:   []*a2apb.Message{{Role: a2apb.Role_ROLE_AGENT, MessageId: "m1", Parts: []*a2apb.Part{text("dup")}}},
		Artifacts: []*a2apb.Artifact{{ArtifactId: "a1", Parts: []*a2apb.Part{text("final")}}},
		Status:    &a2apb.TaskStatus{State: a2apb.TaskState_TASK_STATE_COMPLETED},
	}}})
	if len(ev) != 3 || ev[0].Kind != EventTask || ev[0].ContextID != "c1" || ev[1].Text != "final" || ev[2].Kind != EventCompleted {
		t.Fatalf("got %+v", ev)
	}
}

func TestMapStatusStates(t *testing.T) {
	cases := map[a2apb.TaskState]EventKind{
		a2apb.TaskState_TASK_STATE_COMPLETED:      EventCompleted,
		a2apb.TaskState_TASK_STATE_INPUT_REQUIRED: EventInputRequired,
		a2apb.TaskState_TASK_STATE_CANCELED:       EventFailed,
		a2apb.TaskState_TASK_STATE_AUTH_REQUIRED:  EventFailed,
	}
	for state, want := range cases {
		ev := Map(&a2apb.StreamResponse{Payload: &a2apb.StreamResponse_StatusUpdate{StatusUpdate: &a2apb.TaskStatusUpdateEvent{Status: &a2apb.TaskStatus{State: state}}}})
		if len(ev) != 1 || ev[0].Kind != want || !ev[0].Terminal() {
			t.Errorf("%v: got %+v", state, ev)
		}
	}
	working := Map(&a2apb.StreamResponse{Payload: &a2apb.StreamResponse_StatusUpdate{StatusUpdate: &a2apb.TaskStatusUpdateEvent{
		Status: &a2apb.TaskStatus{State: a2apb.TaskState_TASK_STATE_WORKING, Message: &a2apb.Message{Parts: []*a2apb.Part{text("thinking")}}},
	}}})
	if len(working) != 1 || working[0].Kind != EventStatus || working[0].Terminal() {
		t.Fatalf("working: %+v", working)
	}
}

func TestMapIgnoresUserEcho(t *testing.T) {
	ev := Map(&a2apb.StreamResponse{Payload: &a2apb.StreamResponse_Message{Message: &a2apb.Message{Role: a2apb.Role_ROLE_USER, Parts: []*a2apb.Part{text("me")}}}})
	if len(ev) != 0 {
		t.Fatalf("got %+v", ev)
	}
}

func TestHistoryOrdersTasksAndDedupesArtifacts(t *testing.T) {
	t0 := time.Date(2026, 11, 14, 8, 0, 0, 0, time.UTC)
	later := &a2apb.Task{
		Id:     "t2",
		Status: &a2apb.TaskStatus{Timestamp: timestamppb.New(t0.Add(time.Hour))},
		History: []*a2apb.Message{
			{MessageId: "u2", Role: a2apb.Role_ROLE_USER, Parts: []*a2apb.Part{text("second?")}},
			{MessageId: "x", Role: a2apb.Role_ROLE_AGENT, Parts: []*a2apb.Part{bashCall()}},
		},
		Artifacts: []*a2apb.Artifact{{ArtifactId: "a", Parts: []*a2apb.Part{text("second!")}, Metadata: meta(map[string]any{AuthorKey: "writer"})}},
	}
	earlier := &a2apb.Task{
		Id:     "t1",
		Status: &a2apb.TaskStatus{Timestamp: timestamppb.New(t0)},
		History: []*a2apb.Message{
			{MessageId: "u1", Role: a2apb.Role_ROLE_USER, Parts: []*a2apb.Part{text("first?")}},
			{MessageId: "r1", Role: a2apb.Role_ROLE_AGENT, Parts: []*a2apb.Part{text("first!")}},
		},
		Artifacts: []*a2apb.Artifact{{ArtifactId: "a", Parts: []*a2apb.Part{text("first!")}}},
	}
	got := History([]*a2apb.Task{later, earlier})
	want := []string{"first?", "first!", "second?", "second!"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].Text != w {
			t.Errorf("%d: %q want %q", i, got[i].Text, w)
		}
	}
	if got[3].Author != "writer" || got[3].ID != "t2-a" || got[2].Role != RoleUser {
		t.Errorf("last = %+v", got[3])
	}
}

func TestHistoryKeepsFileParts(t *testing.T) {
	file := &a2apb.Part{Content: &a2apb.Part_Url{Url: "https://example.com/slides.pdf"}, Filename: "slides.pdf", MediaType: "application/pdf"}
	raw := &a2apb.Part{Content: &a2apb.Part_Raw{Raw: []byte("PNG...")}, Filename: "chart.png", MediaType: "image/png"}
	msgs := History([]*a2apb.Task{{
		Id: "t1", Status: &a2apb.TaskStatus{Timestamp: timestamppb.New(time.Unix(1, 0))},
		Artifacts: []*a2apb.Artifact{{ArtifactId: "a1", Parts: []*a2apb.Part{text("Here you go"), file, raw}}},
	}})
	if len(msgs) != 1 || len(msgs[0].Files) != 2 {
		t.Fatalf("msgs = %+v", msgs)
	}
	f, r := msgs[0].Files[0], msgs[0].Files[1]
	if f.Name != "slides.pdf" || f.URL != "https://example.com/slides.pdf" || r.Name != "chart.png" || r.MediaType != "image/png" || r.Size != 6 || r.URL != "" {
		t.Fatalf("files = %+v", msgs[0].Files)
	}
}

func TestToolResultImages(t *testing.T) {
	png := "iVBORw0KGgo" // any base64 payload
	// Claude Code harness: an Anthropic content-block list.
	claude := dataPart("function_response", map[string]any{"id": "c1", "name": "mcp__mcp-desktop__get_desktop_state", "response": map[string]any{"result": []any{
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/jpeg", "data": png}},
		map[string]any{"type": "text", "text": "[Image: source: /data/claude/projects/x/tool-results/blob.png]"},
		map[string]any{"type": "text", "text": `{"screen_width":1280}`},
	}}})
	// MCP shape (other harnesses): {content: [{type: image, data, mimeType}]}.
	mcp := dataPart("function_response", map[string]any{"id": "c2", "name": "zoom", "response": map[string]any{"result": map[string]any{"content": []any{
		map[string]any{"type": "image", "data": png, "mimeType": "image/png"},
		map[string]any{"type": "text", "text": "cropped"},
	}}}})
	got := Tools([]*a2apb.Part{claude, mcp})
	if len(got) != 2 {
		t.Fatalf("tools = %+v", got)
	}
	c := got[0]
	if len(c.Images) != 1 || c.Images[0].MediaType != "image/jpeg" || c.Images[0].Data != png {
		t.Fatalf("claude images = %+v", c.Images)
	}
	if strings.Contains(c.Result, png) || strings.Contains(c.Result, "[Image: source:") || !strings.Contains(c.Result, "screen_width") {
		t.Fatalf("claude result text = %q (no base64, no harness image placeholder, keep the rest)", c.Result)
	}
	if c.Name != "get_desktop_state" || c.Server != "mcp-desktop" {
		t.Fatalf("claude name = %q server = %q", c.Name, c.Server)
	}
	m := got[1]
	if len(m.Images) != 1 || m.Images[0].MediaType != "image/png" || m.Result != "cropped" {
		t.Fatalf("mcp tool = %+v", m)
	}
}

// A stored call's later result keeps its images (screenshots) in History.
func TestHistoryKeepsResultImages(t *testing.T) {
	call := dataPart("function_call", map[string]any{"id": "s1", "name": "mcp__mcp-desktop__get_desktop_state", "args": map[string]any{}})
	res := dataPart("function_response", map[string]any{"id": "s1", "name": "mcp__mcp-desktop__get_desktop_state", "response": map[string]any{"result": []any{
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/jpeg", "data": "QUJD"}},
	}}})
	msgs := History([]*a2apb.Task{{Id: "t1", Status: &a2apb.TaskStatus{Timestamp: timestamppb.New(time.Unix(1, 0))},
		Artifacts: []*a2apb.Artifact{{ArtifactId: "a1", Parts: []*a2apb.Part{call}}, {ArtifactId: "a2", Parts: []*a2apb.Part{res}}}}})
	if len(msgs) != 1 || msgs[0].Tool == nil || len(msgs[0].Tool.Images) != 1 || !msgs[0].Tool.Done {
		t.Fatalf("msgs = %+v", msgs)
	}
}

func thought(s string) *a2apb.Part {
	return &a2apb.Part{Content: &a2apb.Part_Text{Text: s}, Metadata: meta(map[string]any{thoughtKey: true, "adk_thought": true})}
}

func TestThoughtPartsAreKeptApart(t *testing.T) {
	parts := []*a2apb.Part{thought("let me run pi version"), text("pi is dev")}
	if got := Text(parts); got != "pi is dev" {
		t.Fatalf("Text = %q", got)
	}
	if got := Thought(parts); got != "let me run pi version" {
		t.Fatalf("Thought = %q", got)
	}
	// A streamed thought-only artifact becomes a thought delta.
	evs := Map(&a2apb.StreamResponse{Payload: &a2apb.StreamResponse_ArtifactUpdate{ArtifactUpdate: &a2apb.TaskArtifactUpdateEvent{
		Artifact: &a2apb.Artifact{ArtifactId: "a1", Parts: []*a2apb.Part{thought("pi --version")}}}}})
	if len(evs) != 1 || !evs[0].Thought || evs[0].Text != "pi --version" {
		t.Fatalf("events = %+v", evs)
	}
	// History keeps it as a thought message, separate from the reply.
	h := History([]*a2apb.Task{{Id: "t1", Status: &a2apb.TaskStatus{}, Artifacts: []*a2apb.Artifact{
		{ArtifactId: "a1", Parts: []*a2apb.Part{thought("pi --version")}},
		{ArtifactId: "a2", Parts: []*a2apb.Part{text("pi is dev")}},
	}}})
	if len(h) != 2 || !h[0].Thought || h[1].Thought || h[1].Text != "pi is dev" {
		t.Fatalf("history = %+v", h)
	}
}

func TestFilesMarkdownText(t *testing.T) {
	part := func(raw []byte, name, mt string) *a2apb.Part {
		return &a2apb.Part{Content: &a2apb.Part_Raw{Raw: raw}, Filename: name, MediaType: mt}
	}
	big := []byte(strings.Repeat("x", MarkdownLimit+1))
	got := Files([]*a2apb.Part{
		part([]byte("# Plan\n"), "plan.md", "text/markdown"),
		part([]byte("# Notes"), "notes.MD", ""),
		part([]byte("# X"), "x", "text/markdown; charset=utf-8"),
		part(big, "big.md", "text/markdown"),
		part([]byte{0xff, 0xfe}, "bad.md", "text/markdown"),
		part([]byte("a,b"), "t.csv", "text/csv"),
		part([]byte("# no"), "img.md", "image/png"),
	})
	want := []string{"# Plan\n", "# Notes", "# X", "", "", "", ""}
	for i, w := range want {
		if got[i].Text != w {
			t.Errorf("%s: text %q, want %q", got[i].Name, got[i].Text, w)
		}
	}
	if got[3].Size != MarkdownLimit+1 {
		t.Errorf("big size %d", got[3].Size)
	}
}
