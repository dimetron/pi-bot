# 111 Local session logs

Status: Implemented (approved by the user in conversation, 2026-11-15: "then do specs/111-local-session-logs/plan.md", with the defaults: keep everything, always on; a real pi-go turn was logged through the tunnel)
Updated: 2026-11-15
Code: `internal/sessionlog` (new), `internal/desktop` (`Send`, `Respond`, `run`, `Stop`)
Builds on: [006 desktop app](../006-desktop-app/design.md), [109 chat approvals](../109-chat-approvals/design.md)

## 1. Context and problem

Everything PiBot shows in a chat comes from kagent: history (`ListTasks`) and the live A2A stream. When a turn misbehaves (a harness that fails before its first event, like the pi-go "ollama not reachable" error on 2026-11-15; a stream that ends early; a pause the UI can't answer), there is no local record of what the app sent and what it received. kagent's history keeps only tasks it stored, and sessions idle-expire after 7 days.

pi-go keeps one folder per session under `~/.pi-go/sessions/<id>/` (`events.jsonl`, `meta.json`). The user asked for the same in PiBot: `$HOME/.pi-bot/agent/sessions`.

## 2. Goals and non-goals

**Goals:**

- Every chat turn the desktop app runs is appended to a local log: what was sent, every stream event received, errors, stops.
- One folder per kagent session, in pi-go's layout, readable with `jq`.
- Never slows down or breaks a turn.

**Non-goals:**

- Showing or searching the logs in the UI.
- Logging scheduled runs the watcher only reads (they aren't streamed by the app), or backfilling history.
- Uploading logs anywhere. They stay on the Mac.
- Retention or rotation (open question, §8).

## 3. User-visible behaviour

- `~/.pi-bot/agent/sessions/<session id>/` appears when a chat's first turn starts. `<session id>` is the kagent session id (the A2A `contextId`), so a folder matches the chat in the app and in kagent.
  - `meta.json`: `{"sessionId", "agent": "<ns>/<name>", "created"}`, written once.
  - `events.jsonl`: one JSON object per line, appended.
- `PIBOT_SESSIONS_DIR` overrides the root (like pi-go's `PI_SESSIONS_DIR`).
- Nothing changes in the UI.

## 4. Design

**Record**, one line each:

```json
{"time":"2026-11-15T21:58:29.1Z","messageId":"m-…","type":"send","text":"hi"}
{"time":"…","messageId":"m-…","type":"event","event":{"kind":"delta","partId":"…","text":"…"}}
{"time":"…","messageId":"m-…","type":"error","error":"ollama health check: …"}
```

| `type` | When | Payload |
|---|---|---|
| `send` | `Service.Send` | `text` |
| `respond` | `Service.Respond` (109) | `taskId`, `response` (the `chat.Response`) |
| `event` | each event from the A2A stream, before de-duplication | `event` (`chat.Event` as JSON) |
| `error` | the stream returned an error | `error` |
| `stop` | `Service.Stop` | none |

- Events are logged raw, before `partStream` drops repeats, so the log shows what kagent actually sent. Rendered HTML is not logged.
- Tool images: base64 `data` is replaced by its byte length (`"data":"<12345 bytes>"`) so a screenshot doesn't put megabytes in the file.

**Package `internal/sessionlog`:**

- `New(root string) *Log`. `Root()` resolves `PIBOT_SESSIONS_DIR`, else `$HOME/.pi-bot/agent/sessions`.
- `(*Log).Append(sessionID, agent string, rec Record)`: creates the folder (0700) and `meta.json` on first use, appends one line to `events.jsonl` (0600) with `O_APPEND`, one `write` per line. A mutex per process serialises writes.
- Failures (disk full, bad path) are logged once per session with `log.Printf` and otherwise ignored. A session id that isn't a safe single path element (`/`, `..`, empty) is not logged.

**`internal/desktop`:** `Service` gets a `*sessionlog.Log` (nil in tests means off). `Send` and `Respond` log the request, `run` logs each event and the error, `Stop` logs the stop.

## 5. Security and privacy

- Transcripts hold personal data (mail, calendar, finance). The logs are local only: folder 0700, files 0600, under the user's home, never sent anywhere.
- No secrets enter the stream: the kagent token, Langfuse keys and the agent-computer token never pass through `chat.Event`. Sign-in cookie values stay in `internal/browsercookies` (spec 108) and are not logged.
- `~/.pi-bot` is outside the repo, so it can't be committed.

## 6. Test plan

- `internal/sessionlog` with `t.TempDir()`: the first append writes `meta.json` and a line; later appends only add lines; permissions are 0700/0600; an unsafe session id writes nothing; image data is replaced by its size; concurrent appends give whole lines.
- `internal/desktop`: a fake API stream; the log has `send`, the events and the terminal one, in order. `respond` and `stop` likewise.
- Manual: send a message in the rebuilt app, then `jq . ~/.pi-bot/agent/sessions/<id>/events.jsonl`.
- `make test` passes (nocgo: the package is pure Go).

## 7. Rollout and rollback

App-only, no cluster change. Rollback is the previous build; the folder can be deleted at any time.

## 8. Open questions

Resolved on approval: logs are kept forever and are always on. Revisit with a retention setting if the folder grows too large.

As built: `desktop.SetSessionLog` is a package function, not a `Service` method, so Wails doesn't bind it to the frontend.
