# 115 Background chats: automatic reconnect, parallel turns, caching

Status: Implemented, manual checks in the app pending (approved by the user 2026-11-16: "write spec and implement", on the plan proposed in the conversation; open choices taken at the recommended defaults: in-memory cache only, `RevertSession` not used yet)
Updated: 2026-11-16
Code: `internal/kagent` (`Subscribe`, `Transcript`), `internal/desktop` (`run`, reconnect, `Attach`, `Detach`, caches), `cmd/pibot/frontend/app.js`, `style.css`
Builds on: [005 desktop service](../005-desktop-service/design.md), [006 desktop app](../006-desktop-app/design.md), [109 approvals](../109-chat-approvals/design.md), [110 chat turn polish](../110-chat-turn-polish/design.md), [113 profiles](../113-kagent-profiles/design.md)

## 1. Context and problem

How chats sync today (2026-11-16):

- Each reply is one `SendStreamingMessage` gRPC-Web stream (`desktop.run`).
- **A drop is final.** If the stream drops (Wi-Fi, sleep, Tailscale, an SSH tunnel restart from spec 114), the turn ends with an error. The agent goes on working in kagent, but the app never sees the rest until the chat is reopened.
- **Leaving a chat stops the work.** Selecting another agent, or switching profiles, calls `Stop`, which cancels the task in kagent.
- **One reply at a time.** The UI follows a single turn (`state.turn`). Its events for other chats are ignored, and the chat list is locked while a reply runs, although Go already keeps several turns (`Service.turns`).
- **Nothing is cached.** Every chat open reloads the whole transcript (`ListTasks`, all pages, with artifacts). Every agent list load calls `ListAgents` + `ListAgentTemplates`.

What kagent provides, read in the gateway at `v1.0.0-alpha17` and on `main` `eb42f649`:

- **Disconnecting doesn't cancel execution** (`a2agateway.observe`).
- `SubscribeToTask(id)` re-attaches to a running task. A finished task comes back once, as its final snapshot.
- **A repeated send is safe:** a `SendStreamingMessage` with an already accepted `messageId` subscribes to the task that took it instead of starting a new turn (`PrepareSend` → `AcceptedTask`).
- A send that kagent never accepted is refused with "input was not accepted" (`KAGENT_SEND_NOT_ACCEPTED`, `retryAfterMs` 100, or 1000 while `RECOVERING` on `main`), and is safe to retry.

## 2. Goals and non-goals

**Goals:**

- A dropped stream reconnects by itself, and the reply continues in place.
- Leaving a chat, agent or profile never cancels the agent's work. Only Stop does.
- Several chats, with the same or different agents, can run replies at the same time. Each shows its progress when opened.
- Reopening a chat whose reply is still running, also after an app restart, attaches to it live.
- Opening a chat that hasn't changed is instant, and the agent list loads from cache.

**Non-goals:**

- An on-disk cache of transcripts. They hold private content; the session logs of spec 111 already keep raw events.
- `RevertSession` for a turn left open by a runtime crash (`KAGENT_TURN_ACTIVE`, kagent `main` only). That error is shown as is; a later spec can offer the revert.
- Desktop notifications for background replies. An in-app toast and a marker on the chat are enough for now.

## 3. User-visible behaviour

- **Reconnect:** when the stream drops, the "Agent working…" line reads "Reconnecting… (2)" and the app retries after 1, 2, 4, 8, 16 and then 30 s, for up to about 2 minutes. When it gets through, the reply continues. If it can't, the turn ends with the usual error and Retry.
- **Background replies:**
  - Opening another chat or agent while a reply runs no longer stops it. The chat list marks chats with a running reply with a spinner dot, and the agent list marks the agent too.
  - When a background reply finishes, a toast names the agent and the chat, and the chat gets an unread dot until it's opened.
  - Opening that chat shows its transcript so far, then the live reply. Once that reply ends, the transcript reloads from kagent so nothing is duplicated.
- **Rules per chat:**
  - Stop, the send queue (spec 110) and pauses (spec 109) belong to the open chat.
  - New chat, the chat list and deleting another chat stay usable while a reply runs elsewhere. A chat with a running reply can't be deleted.
  - Messages queued in a chat stay with it. They go out when its reply ends, if the chat is open; otherwise when it is next opened.
- **After a restart:** opening a chat whose last task is still working (submitted, working) attaches to it with `SubscribeToTask`.
- **Profile switch (spec 113):** detaches every turn without cancelling it. Its "Switching stops the running reply" warning becomes "Replies keep running on the old server".

## 4. Design

### 4.1 `internal/kagent`

- `Subscribe(ctx, agent, taskID) iter.Seq2[chat.Event, error]`: `lf.a2a.v1.A2AService/SubscribeToTask` with `{tenant, id}`, through `hitl(ctx)`, mapped like `stream`.
- `Transcript(ctx, agent, session) (chat.Transcript, error)`: `History` plus `Running`, the id of the newest task whose state is submitted or working. `History` stays as a wrapper.

### 4.2 `internal/desktop`

**Reconnect in `run`:** the events function becomes a source that can be reopened.

- On a stream error, when the turn didn't end, the context is still live and the error is retryable, `run` waits for the backoff, emits `ChatUpdate{Event: status "Reconnecting… (n)", Reconnecting: true}`, and reopens:
  - with `Subscribe(taskID)` once a task id is known;
  - otherwise with the original call again (same `messageId`; kagent de-duplicates it).
- **Retryable:**
  - transport errors and HTTP 5xx;
  - "chat ended without a final task state";
  - gRPC 14 (UNAVAILABLE), 13 (INTERNAL), 4 (DEADLINE_EXCEEDED) and 10 (ABORTED);
  - any status whose message contains "input was not accepted".
- **Not retryable:** other gRPC statuses and HTTP 4xx. They end the turn as today.
- **Session log:** every attempt is recorded as `reconnect` (spec 111).

**New methods:**

- `Detach(messageID)` cancels only the local stream. kagent keeps working. The turn ends quietly, with `ChatUpdate{Detached: true, Done: true}`.
- `DetachAll()` does the same for every turn and is used on a profile switch.
- `Attach(ns, name, sessionID, taskID) (Turn, error)` runs `Subscribe(taskID)` as a turn, with the same reconnect.
- `Running() []RunningTurn` lists the local turns (`messageId`, `sessionId`, agent). The UI rebuilds its markers from it after a reload.

**Caches (memory only, per server):**

- **Transcript:** stored by session id with the `updatedAt` from the last `Sessions()` call, and only when `Running` is empty.
  - `History` returns the cached copy while the session's `updatedAt` is unchanged and no turn ran on it since.
  - A turn starting or ending on a session drops its entry.
  - At most 50 sessions, oldest dropped first.
- **Agents:** cached for 30 s, dropped by `MoveAgent`, `SetAvatar` and a server switch.
- **Server switch:** clears both caches, along with the Substrate cache of spec 112.

**`History` returns `HistoryView{messages, running}`**, so the UI can attach. It's the one Wails API shape change; the frontend is updated in the same change.

### 4.3 Frontend

- `state.turns` is a `Map` keyed by session id, with `""` for a new chat until its id is known. `state.turn` becomes a getter for the open chat's turn.
- **Chat events** route by `messageId` to their turn. A turn whose chat isn't on screen only ends when `done` arrives (`endTurn` with `background`).
- **Opening a chat with a turn in `state.turns`:** render the history, then a fresh working line, and reset the turn's DOM maps, so later events draw into the open chat. The turn is marked `reattached`, and when it ends the chat reloads its history.
- **Opening a chat with no local turn but `running` set:** `Attach`.
- `selectAgent`, `openSession` and the New chat button no longer call `stopTurn`. A profile switch calls `DetachAll`.
- **Queue:** `state.queues` is a `Map` keyed by session id. `flushQueue` runs for the open chat when its turn ends or when it is opened with no turn.
- **Markers:** CSS classes `running` and `unread` on chat rows, and `running` on agent rows.

## 5. Security and privacy

- The caches are in memory only, cleared on a server switch and dropped at quit.
- No new endpoints. `SubscribeToTask` is a read: kagent authorises it as `AccessRead`.

## 6. Test plan

- **`internal/kagent`:** `Subscribe` against an `httptest` gRPC-Web server checks the path, tenant and id. `Transcript.Running` covers working, completed and input-required.
- **`internal/desktop`** (fake API):
  - a stream that fails once with UNAVAILABLE after a task event reconnects through `Subscribe` and finishes;
  - a failure before the task event re-sends with the same message id;
  - a non-retryable error ends the turn;
  - `Detach` doesn't call Cancel;
  - `Attach` streams;
  - the History cache hits while `updatedAt` is unchanged, misses after a turn or a change, and is not used while a task runs;
  - the Agents cache TTL works and invalidation clears it.
- **Frontend:** a preview with the stub runtime from spec 113: two chats replying at once; switching between them; markers; the toast on a background end; reattach on open.
- **Manual in the app:**
  - Start a long pi-go reply, switch agent, come back: it's still running and finishes.
  - Turn Wi-Fi off for 10 s during a reply: "Reconnecting…", then it continues.
  - Quit during a reply, relaunch, open the chat: it attaches.

## 7. Rollout and rollback

App-only, nothing in the cluster. Roll back with the previous build.

## 8. As built (2026-11-16)

- **`internal/kagent`:**
  - `Subscribe` and `Transcript` (with `Running`).
  - `stream` and `Subscribe` share one `events` helper, which also yields the "chat ended without a final task state" error.
- **`internal/desktop`:**
  - `turns.go`: `retryable`, `Attach`, `Detach`, `DetachAll`, `Running`, and the session log records `attach`, `reconnect` and `detach`.
  - `cache.go`: the transcript cache (at most 50, least recently used dropped first) and the agent cache.
  - `run` became `runTask` plus `pump`, with the reconnect loop.
  - A profile switch (`switchTo`) calls `DetachAll` and clears the caches itself, so the UI doesn't have to.
- **Not retried:** a refusal at stream start that grpcweb returns as HTTP 4xx.
- **Not retried yet:** `KAGENT_TURN_ACTIVE` (kagent `main`). It arrives as a status whose message is the database conflict text, so it isn't matched.
- **Toasts:**
  - `toast` gained an `info` kind (accent colour), used for "<agent> finished in "<chat>"". Clicking it opens that chat.
  - Errors keep the red toast.
- **New chat:** the button is re-enabled as soon as a new chat gets its id, so another chat can start while the first one is still replying.
- **Window reload:** after a reload, `start()` reads `Running()` and tracks the replies Go still follows, so they end cleanly. They are drawn once their chat is opened (`showTurn`).
- **Tests:**
  - `internal/kagent`: `TestSubscribeAttachesToTask`, `TestRunningTask`.
  - `internal/desktop` `turns_test.go`:
    - reconnect through Subscribe;
    - re-send with the same message id before the task is known;
    - a non-retryable error;
    - giving up;
    - Detach without Cancel;
    - Attach;
    - the transcript cache (hit, change, turn, running);
    - the agent cache (TTL, invalidation);
    - the `retryable` table.
  - All of them pass under `-race`.
- **Browser preview** (stub runtime, not the real service):
  - two agents replying at once;
  - the running markers on the agent and the chat;
  - attaching to a still-running chat on open, and its reload when it ends;
  - the info toast opening the chat.
- **Still to check in the real app:** the manual checks in §6, and `SubscribeToTask` through the nginx proxy and Tailscale (open question 1).

## 9. Open questions

1. Is `SubscribeToTask` passed through by the kagent UI nginx `/api/` gRPC-Web proxy and Tailscale, the way `SendStreamingMessage` is? Expected yes, since it is the same gRPC-Web location, but not checked live. If it isn't, reconnect falls back to re-sending with the same message id, which kagent turns into a subscribe on the server side.
2. Should `KAGENT_TURN_ACTIVE` offer `RevertSession` once the cluster runs a kagent that has it?
