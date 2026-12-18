// Package chat turns kagent's A2A protobuf traffic into transcript messages and
// stream events. It is a port of kagent-mobile's A2AMapper / history assembly
// (cncf/kagent/kagent-mobile, LiveKagentService.swift) so the Mac and iOS
// clients render the same conversation the same way.
package chat

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// AuthorKey names the workflow node that wrote a message or artifact.
const AuthorKey = "kagent.dev/a2a/author"

const partTypeKey = "kagent.dev/a2a/part-type"

// thoughtKey marks a model's thinking (ADK thought parts; pi-go also streams
// its live tool transcript this way). The UI shows it apart from the reply.
const thoughtKey = "kagent.dev/a2a/thought"

type Role string

const (
	RoleUser  Role = "user"
	RoleAgent Role = "agent"
	RoleTool  Role = "tool"  // a tool call, with its result once it arrived
	RolePause Role = "pause" // the agent waits for a person (spec 109)
)

// Message is one rendered transcript entry.
type Message struct {
	ID     string    `json:"id"`
	Role   Role      `json:"role"`
	Text   string    `json:"text"`
	Author string    `json:"author,omitempty"`
	Time   time.Time `json:"time"`
	Tool   *Tool     `json:"tool,omitempty"` // set for RoleTool
	// Thought marks a RoleAgent message that is the model's thinking, not its reply.
	Thought bool   `json:"thought,omitempty"`
	Files   []File `json:"files,omitempty"`
	Pause   *Pause `json:"pause,omitempty"` // set for RolePause
}

// File is a file part of a message: a URL, or inline bytes the UI does not
// receive (only their name, type and size).
type File struct {
	Name      string `json:"name"`
	URL       string `json:"url,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
	Size      int    `json:"size,omitempty"`
	// Text is the content of an inline Markdown file, for the chat's preview
	// (spec 116). Empty for other files and for Markdown over MarkdownLimit.
	Text string `json:"text,omitempty"`
}

// MarkdownLimit caps the inline Markdown kept for a preview.
const MarkdownLimit = 256 << 10

// IsMarkdown reports whether a file part holds Markdown, by media type or name.
func IsMarkdown(mediaType, name string) bool {
	mt, _, _ := strings.Cut(strings.ToLower(mediaType), ";")
	ext := strings.ToLower(path.Ext(name))
	md := ext == ".md" || ext == ".markdown"
	return strings.TrimSpace(mt) == "text/markdown" || md && (mt == "" || mt == "text/plain" || mt == "application/octet-stream")
}

// Files returns the file parts.
func Files(parts []*a2apb.Part) []File {
	var out []File
	for _, p := range parts {
		switch c := p.GetContent().(type) {
		case *a2apb.Part_Url:
			name := p.GetFilename()
			if name == "" {
				name = path.Base(c.Url)
			}
			out = append(out, File{Name: name, URL: c.Url, MediaType: p.GetMediaType()})
		case *a2apb.Part_Raw:
			f := File{Name: p.GetFilename(), MediaType: p.GetMediaType(), Size: len(c.Raw)}
			if len(c.Raw) <= MarkdownLimit && IsMarkdown(f.MediaType, f.Name) && utf8.Valid(c.Raw) {
				f.Text = string(c.Raw)
			}
			out = append(out, f)
		}
	}
	return out
}

// Tool is one tool call as kagent's UI shows it: name, arguments and, once
// the function_response arrived, the result.
type Tool struct {
	CallID  string  `json:"callId"`
	Name    string  `json:"name"`
	Server  string  `json:"server,omitempty"`  // MCP server, when the harness names tools mcp__<server>__<tool>
	Summary string  `json:"summary,omitempty"` // one line from the arguments
	Args    string  `json:"args,omitempty"`    // indented JSON
	Result  string  `json:"result,omitempty"`
	Done    bool    `json:"done"`
	IsError bool    `json:"isError,omitempty"`
	Images  []Image `json:"images,omitempty"` // e.g. screenshots from the agent computer
}

// Image is an image a tool returned, base64-encoded.
type Image struct {
	MediaType string `json:"mediaType"`
	Data      string `json:"data"`
}

const (
	maxToolImages    = 4
	maxToolImageSize = 8 << 20 // base64 characters
)

type EventKind string

const (
	EventTask          EventKind = "task"
	EventDelta         EventKind = "delta"
	EventStatus        EventKind = "status"
	EventCompleted     EventKind = "completed"
	EventFailed        EventKind = "failed"
	EventInputRequired EventKind = "input-required"
	EventTool          EventKind = "tool" // a tool call or its result, keyed by Tool.CallID
)

// Event is one step of a live reply.
type Event struct {
	Kind      EventKind `json:"kind"`
	TaskID    string    `json:"taskId,omitempty"`
	ContextID string    `json:"contextId,omitempty"`
	// PartID identifies the bubble a delta belongs to (artifact or message id).
	PartID string `json:"partId,omitempty"`
	Text   string `json:"text,omitempty"`
	Author string `json:"author,omitempty"`
	Append bool   `json:"append,omitempty"`
	Tool   *Tool  `json:"tool,omitempty"`
	// Thought marks a delta of thinking text (PartID is then the thought's own).
	Thought bool `json:"thought,omitempty"`
	// Pause is the structured request of an input-required event, if any.
	Pause *Pause `json:"pause,omitempty"`
}

// Terminal reports whether the event ends the turn.
func (e Event) Terminal() bool {
	return e.Kind == EventCompleted || e.Kind == EventFailed || e.Kind == EventInputRequired
}

// Map normalizes one StreamResponse into events.
func Map(r *a2apb.StreamResponse) []Event {
	switch p := r.GetPayload().(type) {
	case *a2apb.StreamResponse_Task:
		t := p.Task
		events := []Event{{Kind: EventTask, TaskID: t.GetId(), ContextID: t.GetContextId()}}
		var deltas []Event
		for _, a := range t.GetArtifacts() {
			deltas = append(deltas, toolEvents(a.GetParts())...)
			if s := Text(a.GetParts()); s != "" {
				deltas = append(deltas, Event{Kind: EventDelta, PartID: a.GetArtifactId(), Text: s, Author: Author(a.GetMetadata())})
			} else if th := Thought(a.GetParts()); th != "" {
				deltas = append(deltas, Event{Kind: EventDelta, PartID: a.GetArtifactId(), Text: th, Author: Author(a.GetMetadata()), Thought: true})
			}
		}
		// The reply arrives as both history and artifact; prefer artifacts.
		if len(deltas) == 0 {
			for _, m := range t.GetHistory() {
				if s := Text(m.GetParts()); m.GetRole() == a2apb.Role_ROLE_AGENT && s != "" {
					deltas = append(deltas, Event{Kind: EventDelta, PartID: m.GetMessageId(), Text: s, Author: Author(m.GetMetadata())})
				}
			}
		}
		return append(append(events, deltas...), status(t.GetStatus(), t.GetId())...)
	case *a2apb.StreamResponse_ArtifactUpdate:
		a := p.ArtifactUpdate.GetArtifact()
		if tools := toolEvents(a.GetParts()); len(tools) > 0 {
			return tools
		}
		ev := Event{Kind: EventDelta, PartID: a.GetArtifactId(), Author: Author(a.GetMetadata()), Append: p.ArtifactUpdate.GetAppend()}
		if ev.Text = Text(a.GetParts()); ev.Text == "" {
			ev.Text, ev.Thought = Thought(a.GetParts()), true
		}
		if ev.Text == "" {
			return nil
		}
		return []Event{ev}
	case *a2apb.StreamResponse_StatusUpdate:
		return status(p.StatusUpdate.GetStatus(), p.StatusUpdate.GetTaskId())
	case *a2apb.StreamResponse_Message:
		m := p.Message
		s := Text(m.GetParts())
		if m.GetRole() == a2apb.Role_ROLE_USER || s == "" {
			return nil
		}
		return []Event{{Kind: EventDelta, PartID: m.GetMessageId(), Text: s, Author: Author(m.GetMetadata())}, {Kind: EventCompleted}}
	}
	return nil
}

func status(s *a2apb.TaskStatus, taskID string) []Event {
	msg := Text(s.GetMessage().GetParts())
	switch s.GetState() {
	case a2apb.TaskState_TASK_STATE_COMPLETED:
		return []Event{{Kind: EventCompleted}}
	case a2apb.TaskState_TASK_STATE_INPUT_REQUIRED:
		return []Event{{Kind: EventInputRequired, TaskID: taskID, Text: msg, Pause: parsePause(s.GetMessage(), taskID)}}
	case a2apb.TaskState_TASK_STATE_FAILED, a2apb.TaskState_TASK_STATE_REJECTED,
		a2apb.TaskState_TASK_STATE_CANCELED, a2apb.TaskState_TASK_STATE_AUTH_REQUIRED:
		if msg == "" {
			msg = fmt.Sprintf("Agent task ended: %s", strings.TrimPrefix(s.GetState().String(), "TASK_STATE_"))
		}
		return []Event{{Kind: EventFailed, Text: msg}}
	}
	if msg == "" {
		return nil
	}
	return []Event{{Kind: EventStatus, Text: msg}}
}

// History flattens a session's tasks into transcript order, dropping the
// artifacts that repeat an agent history message.
func History(tasks []*a2apb.Task) []Message {
	sorted := append([]*a2apb.Task(nil), tasks...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].GetStatus().GetTimestamp().AsTime().Before(sorted[j].GetStatus().GetTimestamp().AsTime())
	})
	var out []Message
	seen := map[string]bool{}
	toolAt := map[string]int{} // tool message index by task and call id
	for _, t := range sorted {
		at := t.GetStatus().GetTimestamp().AsTime()
		replies := map[string]bool{}
		for _, m := range t.GetHistory() {
			s, files := Text(m.GetParts()), Files(m.GetParts())
			if s == "" && len(files) == 0 {
				continue
			}
			role := RoleAgent
			if m.GetRole() == a2apb.Role_ROLE_USER {
				role = RoleUser
			} else {
				replies[s] = true
			}
			id := m.GetMessageId()
			if id == "" {
				id = fmt.Sprintf("%s-history-%d", t.GetId(), len(out))
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, Message{ID: id, Role: role, Text: s, Author: Author(m.GetMetadata()), Time: at, Files: files})
			}
		}
		for _, a := range t.GetArtifacts() {
			for _, tl := range Tools(a.GetParts()) {
				id := t.GetId() + "-tool-" + tl.CallID
				if i, ok := toolAt[id]; ok { // the result of an earlier call
					out[i].Tool.Result, out[i].Tool.IsError, out[i].Tool.Done, out[i].Tool.Images = tl.Result, tl.IsError, tl.Done, tl.Images
					continue
				}
				toolAt[id] = len(out)
				out = append(out, Message{ID: id, Role: RoleTool, Author: Author(a.GetMetadata()), Time: at, Tool: &tl})
			}
			if th := Thought(a.GetParts()); th != "" && Text(a.GetParts()) == "" {
				id := t.GetId() + "-" + a.GetArtifactId()
				if !seen[id] {
					seen[id] = true
					out = append(out, Message{ID: id, Role: RoleAgent, Text: th, Author: Author(a.GetMetadata()), Time: at, Thought: true})
				}
				continue
			}
			s, files := Text(a.GetParts()), Files(a.GetParts())
			if (s == "" || replies[s]) && len(files) == 0 {
				continue
			}
			if replies[s] {
				s = "" // the text is already in history; keep only the files
			}
			id := t.GetId() + "-" + a.GetArtifactId()
			if !seen[id] {
				seen[id] = true
				out = append(out, Message{ID: id, Role: RoleAgent, Text: s, Author: Author(a.GetMetadata()), Time: at, Files: files})
			}
		}
		// kagent stores the pause payload with the task, so a paused chat
		// can be answered after it is reopened.
		if st := t.GetStatus(); st.GetState() == a2apb.TaskState_TASK_STATE_INPUT_REQUIRED {
			if p := parsePause(st.GetMessage(), t.GetId()); p != nil {
				out = append(out, Message{ID: t.GetId() + "-pause", Role: RolePause, Time: at, Pause: p})
			}
		}
	}
	return out
}

// Text joins the text parts, or returns "" for tool-call activity. Thought
// parts are left out (see Thought).
func Text(parts []*a2apb.Part) string {
	var b strings.Builder
	for _, p := range parts {
		switch p.GetMetadata().GetFields()[partTypeKey].GetStringValue() {
		case "function_call", "function_response":
			return ""
		}
		if t, ok := p.GetContent().(*a2apb.Part_Text); ok && !isThought(p) {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// Thought joins the thought text parts.
func Thought(parts []*a2apb.Part) string {
	var b strings.Builder
	for _, p := range parts {
		if t, ok := p.GetContent().(*a2apb.Part_Text); ok && isThought(p) {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func isThought(p *a2apb.Part) bool {
	f := p.GetMetadata().GetFields()
	return f[thoughtKey].GetBoolValue() || f["adk_thought"].GetBoolValue()
}

// Author returns the node name in metadata, or "".
func Author(m *structpb.Struct) string {
	return strings.TrimSpace(m.GetFields()[AuthorKey].GetStringValue())
}

// hiddenTools are ADK plumbing that kagent's UI does not show as tool calls.
var hiddenTools = map[string]bool{"adk_request_confirmation": true, "adk_request_credential": true, "ask_user": true}

// maxToolResult bounds a result sent to the UI; tools can return whole files.
const maxToolResult = 64 << 10

// Tools returns the tool calls and results carried as data parts.
func Tools(parts []*a2apb.Part) []Tool {
	var out []Tool
	for _, p := range parts {
		kind := p.GetMetadata().GetFields()[partTypeKey].GetStringValue()
		if kind != "function_call" && kind != "function_response" {
			continue
		}
		data := p.GetData().GetStructValue().GetFields()
		tl := Tool{CallID: data["id"].GetStringValue(), Name: data["name"].GetStringValue()}
		if rest, ok := strings.CutPrefix(tl.Name, "mcp__"); ok { // Claude Code: mcp__<server>__<tool>
			if server, tool, ok := strings.Cut(rest, "__"); ok {
				tl.Server, tl.Name = server, tool
			}
		}
		if hiddenTools[tl.Name] {
			continue
		}
		if kind == "function_call" {
			tl.Args, tl.Summary = indent(data["args"]), summary(data["args"])
		} else {
			tl.Done = true
			tl.Result, tl.IsError, tl.Images = result(data["response"])
			if len(tl.Result) > maxToolResult {
				tl.Result = tl.Result[:maxToolResult] + fmt.Sprintf("\n… (%d more bytes)", len(tl.Result)-maxToolResult)
			}
		}
		out = append(out, tl)
	}
	return out
}

func toolEvents(parts []*a2apb.Part) []Event {
	var out []Event
	for _, tl := range Tools(parts) {
		out = append(out, Event{Kind: EventTool, Tool: &tl})
	}
	return out
}

// result extracts what kagent's UI shows for a function response: the result
// string, the text and images of MCP content items, an error, or the JSON.
// Content items come as an MCP list ({content: [...]}, type image with data
// and mimeType) or, from the Claude Code harness, as Anthropic blocks (a bare
// list, type image with source {type: base64, media_type, data}).
func result(v *structpb.Value) (string, bool, []Image) {
	resp := v.GetStructValue().GetFields()
	isErr := resp["isError"].GetBoolValue() || resp["is_error"].GetBoolValue()
	if e, ok := resp["error"]; ok {
		return valueText(e), true, nil
	}
	r, ok := resp["result"]
	if !ok {
		return indent(v), isErr, nil
	}
	items := r.GetListValue()
	if items == nil {
		items = r.GetStructValue().GetFields()["content"].GetListValue()
		isErr = isErr || r.GetStructValue().GetFields()["isError"].GetBoolValue()
	}
	if items == nil {
		return valueText(r), isErr, nil
	}
	var texts []string
	var images []Image
	for _, it := range items.GetValues() {
		f := it.GetStructValue().GetFields()
		switch f["type"].GetStringValue() {
		case "image":
			img := Image{MediaType: f["mimeType"].GetStringValue(), Data: f["data"].GetStringValue()}
			if src := f["source"].GetStructValue().GetFields(); src != nil {
				img = Image{MediaType: src["media_type"].GetStringValue(), Data: src["data"].GetStringValue()}
			}
			if img.Data != "" && len(img.Data) <= maxToolImageSize && len(images) < maxToolImages {
				images = append(images, img)
			}
		case "text":
			t := f["text"].GetStringValue()
			// The Claude Code harness adds a pointer to its own copy of the image.
			if !strings.HasPrefix(t, "[Image: source: ") {
				texts = append(texts, t)
			}
		default:
			texts = append(texts, indent(it))
		}
	}
	return strings.Join(texts, "\n"), isErr, images
}

func valueText(v *structpb.Value) string {
	if s, ok := v.GetKind().(*structpb.Value_StringValue); ok {
		return s.StringValue
	}
	return indent(v)
}

func indent(v *structpb.Value) string {
	if v == nil {
		return ""
	}
	// Not json.MarshalIndent: it escapes & < > as \u0026 etc., which the UI
	// would then show literally. The UI inserts this as text, never as HTML.
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v.AsInterface()); err != nil {
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// summary picks one line from the arguments: a description or the first
// string argument, the way kagent's tool cards label a call.
func summary(v *structpb.Value) string {
	args := v.GetStructValue().GetFields()
	line := args["description"].GetStringValue()
	if line == "" {
		for _, k := range []string{"command", "query", "path", "file_path", "url", "pattern", "prompt"} {
			if line = args[k].GetStringValue(); line != "" {
				break
			}
		}
	}
	line = strings.Join(strings.Fields(line), " ")
	if r := []rune(line); len(r) > 100 {
		line = string(r[:100]) + "…"
	}
	return line
}

// Title names a chat after its first message, the way kagent's UI does
// (deriveSessionTitle): the first 20 characters, then "...".
func Title(firstMessage string) string {
	r := []rune(strings.Join(strings.Fields(firstMessage), " "))
	if len(r) > 20 {
		return string(r[:20]) + "..."
	}
	return string(r)
}
