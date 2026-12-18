package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	apia2a "github.com/kagent-dev/kagent/go/api/a2a"
	"google.golang.org/protobuf/types/known/structpb"
)

// HITLExtensionURI is kagent's human-in-the-loop A2A extension. A client that
// requests it gets a structured payload with every pause; without it a pause
// is prose with no id to answer (spec 109).
const HITLExtensionURI = apia2a.HITLExtensionURI

// Pause is an agent waiting for a person: a tool approval or a question.
type Pause struct {
	Kind      string      `json:"kind"` // "approval" or "question"
	TaskID    string      `json:"taskId"`
	RequestID string      `json:"requestId,omitempty"` // ask_user_request id
	Hint      string      `json:"hint,omitempty"`
	Subagent  string      `json:"subagent,omitempty"` // the agent bound as a tool that asked
	Tools     []PauseTool `json:"tools,omitempty"`
	Questions []Question  `json:"questions,omitempty"`
}

// PauseTool is one tool call awaiting a decision.
type PauseTool struct {
	ID      string `json:"id"` // the decision id to answer with
	CallID  string `json:"callId,omitempty"`
	Name    string `json:"name"`
	Server  string `json:"server,omitempty"`
	Summary string `json:"summary,omitempty"`
	Args    string `json:"args,omitempty"`
}

// Question is one question from ask_user.
type Question struct {
	Question string   `json:"question"`
	Choices  []string `json:"choices,omitempty"`
	Multiple bool     `json:"multiple,omitempty"`
}

const (
	PauseApproval = "approval"
	PauseQuestion = "question"
)

// parsePause reads the HITL payload of an input-required status message, or
// returns nil when there is none (extension not requested, BYO harness).
func parsePause(m *a2apb.Message, taskID string) *Pause {
	raw := m.GetMetadata().GetFields()[HITLExtensionURI].GetStructValue()
	if raw == nil {
		return nil
	}
	b, err := json.Marshal(raw.AsMap())
	if err != nil {
		return nil
	}
	switch raw.GetFields()["type"].GetStringValue() {
	case apia2a.HITLTypeToolApprovalRequest:
		var req apia2a.ToolApprovalRequest
		if json.Unmarshal(b, &req) != nil {
			return nil
		}
		// A nested request is decided on the subagent's calls (kagent's
		// VisibleTools); the answer still goes to the parent task.
		tools, p := req.Tools, &Pause{Kind: PauseApproval, TaskID: taskID, Hint: req.Hint}
		if req.Nested != nil {
			tools, p.Subagent = req.Nested.Tools, req.Nested.SubagentName
		}
		for _, t := range tools {
			p.Tools = append(p.Tools, pauseTool(t))
		}
		if len(p.Tools) == 0 {
			return nil
		}
		return p
	case apia2a.HITLTypeAskUserRequest:
		var req apia2a.AskUserRequest
		if json.Unmarshal(b, &req) != nil || req.ID == "" || len(req.Questions) == 0 {
			return nil
		}
		p := &Pause{Kind: PauseQuestion, TaskID: taskID, RequestID: req.ID}
		if req.Nested != nil {
			p.Subagent = req.Nested.SubagentName
		}
		for _, q := range req.Questions {
			p.Questions = append(p.Questions, Question{Question: q.Question, Choices: q.Choices, Multiple: q.Multiple})
		}
		return p
	}
	return nil
}

func pauseTool(t apia2a.HITLTool) PauseTool {
	pt := PauseTool{ID: t.ID, CallID: t.CallID, Name: t.Name}
	if rest, ok := strings.CutPrefix(pt.Name, "mcp__"); ok {
		if server, tool, ok := strings.Cut(rest, "__"); ok {
			pt.Server, pt.Name = server, tool
		}
	}
	if args, err := structpb.NewValue(t.Args); err == nil && len(t.Args) > 0 {
		pt.Args, pt.Summary = indent(args), summary(args)
	}
	return pt
}

// Response is a person's answer to a Pause.
type Response struct {
	Kind      string     `json:"kind"`
	RequestID string     `json:"requestId,omitempty"`
	Approvals []Approval `json:"approvals,omitempty"`
	Answers   [][]string `json:"answers,omitempty"` // per question, in order
	// Names labels the decided tools by id, only for the transcript text.
	Names map[string]string `json:"names,omitempty"`
}

// Approval decides one PauseTool.
type Approval struct {
	ID       string `json:"id"`
	Approved bool   `json:"approved"`
	Reason   string `json:"reason,omitempty"`
}

// Validate checks what can be checked without the request; kagent matches
// the decisions against the stored request.
func (r Response) Validate() error {
	switch r.Kind {
	case PauseApproval:
		if len(r.Approvals) == 0 {
			return errors.New("decide at least one tool call")
		}
		seen := map[string]bool{}
		for _, a := range r.Approvals {
			if a.ID == "" || seen[a.ID] {
				return fmt.Errorf("tool decision id %q is empty or repeated", a.ID)
			}
			seen[a.ID] = true
			if a.Approved && a.Reason != "" {
				return fmt.Errorf("an allowed call can't have a reason (%s)", a.ID)
			}
		}
	case PauseQuestion:
		if r.RequestID == "" || len(r.Answers) == 0 {
			return errors.New("the answer has no request id or answers")
		}
		for i, a := range r.Answers {
			if len(a) == 0 || strings.TrimSpace(strings.Join(a, "")) == "" {
				return fmt.Errorf("question %d has no answer", i+1)
			}
		}
	default:
		return fmt.Errorf("unknown response kind %q", r.Kind)
	}
	return nil
}

// Payload is the HITL extension metadata kagent expects for r.
func (r Response) Payload() (*structpb.Struct, error) {
	var v any
	if r.Kind == PauseApproval {
		resp := apia2a.ToolApprovalResponse{Type: apia2a.HITLTypeToolApprovalResponse}
		for _, a := range r.Approvals {
			resp.Approvals = append(resp.Approvals, apia2a.ToolApproval{ID: a.ID, Approved: a.Approved, RejectionReason: a.Reason})
		}
		v = resp
	} else {
		resp := apia2a.AskUserResponse{Type: apia2a.HITLTypeAskUserResponse, ID: r.RequestID}
		for _, a := range r.Answers {
			resp.Answers = append(resp.Answers, apia2a.AskUserAnswer{Answer: a})
		}
		v = resp
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return structpb.NewStruct(m)
}

// Text is the answer as it reads in the transcript.
func (r Response) Text() string {
	if r.Kind == PauseQuestion {
		var parts []string
		for _, a := range r.Answers {
			parts = append(parts, strings.Join(a, ", "))
		}
		return strings.Join(parts, "; ")
	}
	var parts []string
	for _, a := range r.Approvals {
		name := r.Names[a.ID]
		if name == "" {
			name = a.ID
		}
		switch {
		case a.Approved:
			parts = append(parts, "Allowed "+name+".")
		case a.Reason != "":
			parts = append(parts, "Denied "+name+": "+a.Reason)
		default:
			parts = append(parts, "Denied "+name+".")
		}
	}
	return strings.Join(parts, " ")
}
