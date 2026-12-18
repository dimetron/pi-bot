# 109 Chat approvals and questions

Status: Implemented (manual check in the rebuilt app pending; approved by the user in conversation, 2026-11-15: "approve - borrow and do it")
Updated: 2026-11-15
Code: `internal/grpcweb`, `internal/kagent` (`kagent.go`), `internal/chat` (`hitl.go`, `chat.go`), `internal/desktop` (`desktop.go`), `cmd/pibot/frontend` (`app.js`, `style.css`)
Builds on: [003 chat mapping](../003-chat-mapping/design.md), [005 desktop service](../005-desktop-service/design.md), [006 desktop app](../006-desktop-app/design.md)

## 1. Context and problem

See [brief.md](brief.md). In short, a kagent pause can't be answered from PiBot because the app never requests the HITL extension.

## 2. Goals and non-goals

As in the brief.

## 3. User-visible behaviour

**Tool approval.** When the agent stops before a protected tool call, the turn's "Working" line ends and an approval card appears in the transcript:

- The header reads "Needs your approval", plus "· asked by <subagent>" when the request is nested.
- The hint text kagent sends, if any.
- One row per pending call: the tool name, its one-line summary, and its arguments, which expand on click. Each row has **Allow** and **Deny** buttons.
  - Deny opens an optional "Reason (the agent sees this)" field.
- **Send** is enabled once every row has a decision. With a single call, Allow sends at once, and Deny with its reason sends on **Send**.
- After sending, the card folds into one line: "Allowed read_file", or "Denied delete_file: <reason>", or "Allowed 2, denied 1". The resumed turn streams below it.

**Question.** When the agent calls `ask_user`, a question card appears:

- The header reads "The agent asks", or "<subagent> asks".
- One block per question:
  - with choices, they are shown as buttons, single-select or multi-select (`multiple`);
  - without choices, there is a text field.
- **Send** is enabled once every question has an answer. A single question with single-select choices is answered by the pick itself. With a single free-text question, the card has no field. Instead, the composer's placeholder changes to "Answer: <question>" and the next message sent is the answer.
- After sending, the card folds into "Answered: <answers>".

**While a pause is open**, the composer is locked unless it is the answer (the single free-text case), and its placeholder points at the card. Stop and New chat stay available. A new chat, or another chat, leaves the paused task as it is.

**Reopening a paused chat** (history whose last task is `INPUT_REQUIRED` with a payload) shows the card live again. Answered pauses in history show only what the transcript holds: the user's answer message.

**A pause without a payload** (a BYO harness such as pi-go that doesn't implement the extension, or a task paused before this change) keeps today's text bubble, with a muted note below it: "PiBot can't answer this: the agent sent no request to reply to."

## 4. Design

### 4.1 Requesting the extension

`internal/grpcweb` gains `WithHeader(ctx, key, value) context.Context`. `post` copies those headers onto the request. `internal/kagent` wraps the context of every A2A call (`SendStreamingMessage`, `ListTasks`, `CancelTask`) with `A2A-Extensions: https://kagent.dev/extensions/hitl/v1`. Sending it on reads is harmless, according to kagent's docs.

### 4.2 Reading a pause (`internal/chat/hitl.go`)

`chat.Pause` is the UI shape:

```go
type Pause struct {
    Kind      string         // "approval" | "question"
    TaskID    string
    RequestID string         // ask_user_request.id; empty for approvals
    Hint      string
    Subagent  string         // nested.subagent_name
    Tools     []PauseTool    // ID (decision id), CallID, Name, Server, Summary, Args (indented JSON)
    Questions []Question     // Question, Choices, Multiple
}
```

`parsePause(msg *a2apb.Message, taskID string) *Pause`:

1. Reads `msg.Metadata[HITLExtensionURI]` (a structpb Struct).
2. Marshals it to JSON and decodes it into `apia2a.ToolApprovalRequest` or `apia2a.AskUserRequest`, keyed on `type`. These are kagent's own types (`github.com/kagent-dev/kagent/go/api/a2a`), from the same commit as the controller.
3. Maps the result to `Pause`. The calls to decide are `nested.tools` when the request is nested, otherwise `tools`, as in kagent's `VisibleTools` and `ValidateToolApprovalResponse` (`go/api/a2a/hitl.go`). Tool names get the same `mcp__server__tool` split and summary as tool cards.

An unknown `type` or an empty tool list returns nil, so the text fallback applies.

`status()` attaches the pause to the `input-required` event (`Event.Pause`). `Map` passes the task id it already has: `Task.Id`, or `TaskStatusUpdateEvent.TaskId`.

`History` appends `Message{Role: "pause", Pause: p}` after a task's messages when that task's current state is `INPUT_REQUIRED` and it carries a payload.

### 4.3 Answering (`chat.Response` → `kagent.Client.Respond`)

```go
type Response struct {
    Kind      string     // "approval" | "question"
    RequestID string
    Approvals []Approval // ID, Approved, Reason
    Answers   [][]string // one entry per question, in order
}
```

`Client.Respond(ctx, agent, sessionID, taskID, messageID string, r chat.Response)` sends `SendStreamingMessage` with:

- `Message{TaskId: taskID, ContextId: sessionID, Extensions: [URI], Metadata: {URI: payload}}`;
- a text part that reads like the transcript: "Allowed read_file. Denied delete_file: <reason>." for an approval, or the answers joined with "; " for a question.

The payload is `apia2a.ToolApprovalResponse` or `apia2a.AskUserResponse`, marshalled to JSON and converted to structpb.

`Respond` checks what it can without the request (on the CopilotKit and AG-UI resume rules):

- at least one decision, with no duplicate ids;
- no reason on an approved call (kagent rejects it);
- every question has at least one answer.

The frontend enables Send only once every pending call or question is decided. kagent checks the decisions against the stored request and rejects a response that is incomplete.

The stream it returns is the same as `Send`'s, since both share one `stream` helper.

`desktop.Service.Respond(namespace, name, sessionID, taskID string, r chat.Response) (Turn, error)` runs the same goroutine as `Send`. That body is factored into `s.run`.

### 4.4 Frontend

- **During a turn,** `input-required` with `event.pause` inserts `pauseCard(pause)` in place of the plain bubble and sets `state.pause`. The card binds to the tool card with the same `callId`, if present, and marks that card "waiting for you".
- **Answering** calls `api("Respond", …)` and then follows the same turn path as the composer: `startTurn()`, factored out of the submit handler.
- **Opening history** renders a `pause` message as a live card. Only the last message can be pending, because a later task means the pause was left behind; any earlier pause is rendered folded as "Not answered".
- **Visual pattern:** OpenBot's inline approval (a quiet bordered card, neutral wording, no alarm colours). Labels are "Allow" and "Deny", not "Approve"/"Reject", as in OpenBot's `CHOICE_WORDS`.

### 4.5 Failure modes

- **Respond fails before the stream starts** (for example "task is not waiting", because the task was answered elsewhere or cancelled). The card shows the error and stays answerable; a reload of the chat shows the real state.
- **A nested request** (a pause raised by an agent bound as a tool) carries the subagent's own task and context ids. The client still answers the parent `taskId`: kagent reads the stored request on the parent task and forwards the decision to the subagent (`processNestedApproval` in `go/adk/pkg/a2a/hitl.go`). Beyond that, the client uses `nested` only for the label and the list of calls.
- **The claude and codex harnesses** keep only one pending request across a suspension. This changes nothing in the client.

## 5. Security and privacy

- No new Secrets and no egress change.
- Tool arguments are inserted as text, never as HTML, like tool cards.
- Rejection reasons and answers go only to kagent.

## 6. Test plan

- **`internal/grpcweb`:** `WithHeader` reaches the server (httptest).
- **`internal/chat`:**
  - parse a tool approval request (incl. `mcp__` names and nested);
  - parse an ask-user request;
  - an unknown type gives nil;
  - `History` appends a pause only for an `INPUT_REQUIRED` task with a payload;
  - the response text wording.
- **`internal/kagent`:** a fake gRPC-Web server records the extension header on `SendStreamingMessage` and `ListTasks`. `Respond` sends `TaskId`, `Extensions` and the metadata payload, and rejects incomplete responses.
- **`internal/desktop`:** `Respond` streams like `Send`.
- **Cluster smoke test:** ask a `kagent`-harness agent (`chief-of-staff`) to use `ask_user`, answer it through `kagent.Client.Respond`, and check that the turn completes with the answer. Tool approval needs `requireApproval` on a binding, which is a cluster change (§7), so it is covered by unit tests only until an agent gets it.

## 7. Rollout and rollback

App-only, with no cluster objects touched. Rollback is the previous build. A pause raised by the old build has no payload and can't be recovered; only new turns get cards.

## 8. Open questions

- Scheduled runs that pause wait forever with nobody watching. Should `internal/watch` raise an alert for an execution whose session is `INPUT_REQUIRED`, or should unattended agents set `disableAskUser`?
- pi-go (BYO) doesn't implement the extension. Track it upstream.
