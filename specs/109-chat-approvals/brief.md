# 109 Chat approvals and questions: brief

## Problem

kagent can pause an agent mid-turn (A2A task state `INPUT_REQUIRED`) for two reasons:

- a tool on an AgentTemplate binding with `requireApproval: true` is about to run (`tool_approval_request`);
- the agent calls the built-in `ask_user` tool (`ask_user_request`).

PiBot never requests kagent's HITL extension (`https://kagent.dev/extensions/hitl/v1`). So every pause reaches the app as prose, without a request id. The chat shows a plain bubble ("Approval is required for tool(s): …"), and nobody can answer it, so the task waits forever. kagent's docs say: "A send that omits the header produces a pause that no one can answer."

## Goals

- Request the extension on every A2A call the app makes.
- Show a tool approval as a card in the transcript, at the place of the paused call: Allow or Deny per call, with an optional reason for a denial.
- Show a question as a card with its choices, or let the composer answer a single free-text question.
- Send the answer on the same task and stream the resumed turn like any other reply.
- Reopening a chat that is still paused shows the card again (kagent stores the payload with the task).

## Non-goals

- Turning on `requireApproval` for any agent. That is a cluster change, made per agent later and with its own OK.
- "Allow for this conversation" or "Always allow". kagent has no allowance model; every call pauses.
- Notifications or a tray "Waiting on you" list for paused scheduled runs. This is a follow-up; see the open questions in design.md.

## Options considered

1. **Adopt OpenBot / CopilotKit as the stack.** Rejected: a second control plane, it doesn't speak A2A, it needs a CopilotKit licence or Intelligence key, and it breaks AGENTS.md §3.
2. **AG-UI Go SDK for interrupt types.** Rejected: it adds logrus and uuid for a transport we don't use.
3. **kagent's own `go/api/a2a` HITL types** (already in our pinned module, at the same commit as the controller) plus UX borrowed from OpenBot (`components/approvals/inline-approval.tsx`, `question-notice.tsx`) and CopilotKit (`hooks/use-human-in-the-loop.tsx`, `use-interrupt.tsx`). **Chosen.**

Reference clones: `tmp/copilot-kit/{OpenBot,CopilotKit,ag-ui}` (MIT), `tmp/kagent` (`docs/.../agents/human-in-the-loop.md`, `go/api/a2a/hitl.go`).
