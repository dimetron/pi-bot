# 110 Chat turn polish (borrowed from CopilotKit and OpenBot)

Status: Implemented (manual check in the rebuilt app pending; approved by the user in conversation, 2026-11-15: "approve - borrow and do it")
Updated: 2026-11-15
Code: `cmd/pibot/frontend` (`app.js`, `index.html`, `style.css`)
Builds on: [006 desktop app](../006-desktop-app/design.md), [109 chat approvals](../109-chat-approvals/design.md)

## 1. Context and problem

PiBot's chat works, but a turn reads coarsely:

- tool groups say "Working… · N steps" with no sense of time or of what is running;
- a call that never finished (Stop, a failed turn) stays "running…" forever;
- thinking is a closed "Thinking" box even while it streams;
- any content growth yanks the view to the bottom unless the user is more than 80 px up;
- typing during a reply is refused;
- a send that fails loses the typed text.

CopilotKit 1.88.0 and OpenBot (both MIT, clones in `tmp/copilot-kit/`) solve each of these with small, framework-free logic. This spec ports that logic into the vanilla-JS frontend. Research summary: [109 brief](../109-chat-approvals/brief.md), "Options considered".

## 2. Goals and non-goals

**Goals:** items A–J below, frontend only, no new dependency, no Go API change.

**Non-goals, and why:**

- **Paced text reveal** (OpenBot `paced-reveal.ts`). It paces raw text that the browser renders, but our Markdown is rendered in Go and morphed per frame. Pacing HTML would mean a Go-side throttle; deferred.
- **Pin-to-send scroll** (CopilotKit `use-pin-to-send.ts`). It conflicts with follow-to-bottom, and one model is enough.
- **Attachments, suggestions, regenerate, edit and branching, voice, MCP Apps.** Each needs its own spec. Branching needs kagent history forks.

## 3. User-visible behaviour

**A. Work summary on tool groups** (CopilotKit `CopilotChatWorkSummary.tsx`, `tool-call-layout.ts`).

- **While running:** "Working 4s · <tool> <summary>", naming the call that is running now. The seconds tick.
- **When the turn ends:**
  - live turns read "Worked for 9s · 7 tools · 1 failed";
  - groups from history read "Used 7 tools · 1 failed", since there is no timing.
- **Names:** after the label, up to three distinct names with counts, such as "run_command ×2, read_file +1".

**B. Stopped calls** (CopilotKit `CopilotChatToolCallGroup.tsx` `CallStatus`). When a turn ends, each card still running becomes **stopped**: a grey "stopped" state with the result text "No result: the turn ended first." Stopped calls count neither as failed nor as done.

**C. Thinking** (CopilotKit `CopilotChatReasoningMessage.tsx`).

- **While a thought streams:** the block is open, its body is capped at about 12 lines and scrolls, and the header shimmers "Thinking…".
- **When the turn ends:** the header becomes "Thought for 12s" (or "1m 5s"). The block closes unless the user opened or closed it during the stream.
- **From history:** the block reads "Thought" and stays closed.

**D. Follow-scroll intent** (OpenBot `follow-intent.tsx` `nextFollow`).

- **Pausing:** auto-scroll stops only on the user's own intent: wheel up, PageUp, Home or ArrowUp in the transcript, dragging the scrollbar, or selecting text.
- **Resuming:** it starts again when the user scrolls back within 80 px of the bottom, or sends.
- **Content growth never changes the state.** Opening a tool card or a thought no longer moves the view.

**E. Queue while busy** (OpenBot `composer/queue.ts`).

- **Queueing:** while a reply streams, Enter or Send with text queues the message instead of refusing it. It shows as a faded user bubble marked "Not sent yet", with ✕ to remove it.
- **Sending:** when the turn ends, however it ends, all queued texts go out as one message, joined with blank lines.
- **On failure:** the texts return to the composer.
- **Exceptions:** an open approval (109) holds the queue, and a queued message never answers a question.
- **Buttons:** Send shows next to Stop whenever the composer has text during a turn.

**F. Input methods** (OpenBot `lib/composing.ts`). Enter is ignored while a Japanese, Chinese or Korean input method is still composing: `isComposing`, or `keyCode === 229` for WebKit.

**G. Slash commands** (OpenBot `composer/draft.ts`).

- **Opening the menu:** typing `/` at the start of the composer opens a menu that filters as you type. Arrow keys move, Enter or Tab runs, Esc closes.
- **Commands,** all client-side actions:

| Command | Does |
|---|---|
| `/new` | Starts a new chat |
| `/schedules` | Opens the panel's Schedules tab |
| `/activity` | Opens the panel's Activity tab |
| `/library` | Opens the panel's Library tab |
| `/computer` | Opens the agent computer screen (only when the agent has it) |
| `/chats` | Shows or hides the chats list |

- **Other slashes:** a `/` that isn't at the start, or text that matches no command, is sent as typed.

**H. Failed send** (OpenBot `channel-chat.tsx` `NOT_SENT`). If Send fails before a reply starts, the user bubble is removed, the composer gets the text back, and the error reads "Your message wasn't sent. Try again. (<reason>)".

**I. Empty chat intro** (OpenBot `conversation-intro.tsx`). A new chat shows the agent's avatar, its name, its description (if any) and "Message <name>" over the dot-matrix pattern, instead of "No messages yet".

**J. Retry a failed turn** (added 2026-11-15 at the user's request). When a turn fails after it started (a stream error such as `INTERNAL_ERROR; received from peer`, or a failed task), the red error bubble gets a **Retry** button. It sends the user message above it again through the composer, like Replay, so the queue and an open pause apply the same way. Stop ("Stopped.") and a send that never started (H) get no Retry: H already puts the text back.

**Shared styling** (CopilotKit `globals.css` `.cpk-shimmer` and `pulse`, OpenBot `.tool-line-running`):

- one shimmer for "Working" and "Thinking" text;
- one pulse for running dots;
- both static under `prefers-reduced-motion`.

## 4. Design

All of this is in `app.js` and `style.css`.

- **Turn state** (`state.turn`) gains `startedAt`, a `ticker` (one 1 s `setInterval` per turn that refreshes live group and thought headers), `thoughtsTouched: Set`, and `queue: []` (kept on `state`, not on the turn).
- **`updateGroup(node, live)`:**
  - computes the running card (the last card with `data-state=running`) and the counts by state;
  - names come from `.tool-name` with counts;
  - the elapsed time is `now - node.dataset.started`, with `started` set when the group is created in a live turn.
- **`endTurn()`**, called on `done`:
  - marks running cards stopped;
  - closes thoughts not touched by the user and sets their duration;
  - stops the ticker;
  - flushes the queue.
- **`follow`** is a two-state machine (`"following" | "paused"`) with a pure `nextFollow(state, event)`. Event listeners on the transcript feed it.
  - `flushPatches` and the chat handler scroll only when the state is `following`.
  - Programmatic scrolls set a short guard flag, so they never count as user intent.
- **Slash menu:** an absolutely positioned list above the composer, with the ARIA combobox/listbox pattern (`aria-activedescendant`).
- **`startTurn(promise, text)`** is shared by the composer, Replay, the queue flush and Respond (109).

## 5. Security and privacy

No change: no new data leaves the app, and all inserted text uses `textContent`.

## 6. Test plan

- **Logic:** `nextFollow` and the slash-command matcher are pure functions in `app.js`. No JS test harness exists (§3, no npm), so they are kept small and checked by hand in the running app.
- **Manual check in the rebuilt app (`make app`):**
  - a tool-using turn shows "Working Ns · <tool>" and then "Worked for …";
  - Stop mid-tool gives "stopped";
  - a pi-go turn shows a live thought that closes into "Thought for Ns";
  - scroll up mid-stream stays put;
  - a message typed mid-turn queues and then sends;
  - `/sch` + Enter opens Schedules;
  - Send with the tunnel down restores the text;
  - a new chat shows the intro.
- `make test` still passes (`go vet`, nocgo).

## 7. Rollout and rollback

App-only. Rollback is the previous build.

## 8. Open questions

- Should the queue flush as one message, as now, or as separate turns? OpenBot sends one, to avoid a burst of turns.
