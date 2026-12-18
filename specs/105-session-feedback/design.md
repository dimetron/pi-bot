# 105: Report a chat with 👍 / 👎 (Langfuse session score)

Status: Implemented in the app (2026-11-15); the cluster step §5.4 awaits the user's OK; the manual check in the app is pending
Updated: 2026-11-15
Covers:
- `cmd/pibot/frontend/app.js` (agent panel, Activity tab, [006](../006-desktop-app/design.md)), `settings.js`, `index.html`, `style.css`
- `internal/desktop` (`feedback.go`: `ReportSession`, `SaveLangfuse`, `TestLangfuse`, Settings fields, [005](../005-desktop-service/design.md))
- a new `internal/feedback` package: a minimal Langfuse scores client
- `internal/settings` (Langfuse URL and keys)
- optional, cluster: ConfigMap `observability/langfuse-otel` (§5.4)

## 1. Context and problem

When an agent run goes wrong, for example `400 Bad Request: The prompt is too
long: 1260371, model maximum context length: 1048576 (ref: b6a6…)`, nothing
records it. The chat just sits in the list, and nobody can later find "the
chats that went badly" to debug a prompt, a tool or a revision.

The request was a thumbs up/down "Report session" control saved "to the DB
through the kagent API". **kagent can't store that** (checked 2026-11-15):
- alpha17's protos (`proto/kagent/api/v1/*.proto`) have no feedback service.
- `Session` has only `name` writable; `labels` is `reserved`.
- The live dev build (`v1.0.0-alpha17-76-g285b0158`) UI bundle has no feedback
  feature either.

The cluster already ships every kagent trace to **Langfuse Cloud (EU)**
through the OTel collector `observability/langfuse-otel`. Langfuse stores
user feedback as **scores**, and a score can target a whole session. The user
chose that store (2026-11-15).

## 2. Goals and non-goals

Goals:
- A **Report this chat** button in the agent panel's Activity tab, next to
  Checkpoint and Clone chat: 👍 or 👎 for the open chat, then an optional
  comment.
- Save it as one Langfuse score on the kagent session id, carrying the agent,
  its revision and model, and the error text and `ref` if the chat failed.
- Re-rating the same chat replaces the earlier score instead of adding one.
- Langfuse keys are set in Settings and never reach JavaScript.

Non-goals:
- Per-message ratings (the score is per chat). This could be a later spec.
- Reading scores back from Langfuse to show a history or dashboards. The
  Langfuse UI does that.
- Changing kagent, or adding a feedback service to it (a separate decision,
  AGENTS.md §4).
- Rating scheduled-run sessions from Alerts. They open as a chat, so they can
  be rated from the panel like any other.

## 3. User-visible behaviour

**Activity → Computer card, next to Checkpoint and Clone chat** (changed 2026-11-15 at the user's request: one button styled like the others, instead of a 👍 👎 row under Revision):

```
This chat's sandbox   Awake
Sandbox  session-…
[Checkpoint] [Clone chat] [Report this chat]
```

- **The button** is a ghost button like its neighbours. It appears only while a chat is open, because the Computer card has no actions without one. Without Langfuse set up in Settings, it is disabled with the title "Set up Langfuse in Settings to report chats".
- **Clicking it** opens a rating form in its own card, right below the Computer card:
  - "👍 Went well" and "👎 Went wrong" (`aria-pressed`);
  - one optional comment box;
  - **Cancel** and **Send**. Send stays disabled until a thumb is picked.
- **Keys:** Esc or Cancel closes the form and saves nothing; ⌘↩ sends. Clicking the button again closes the form, and so does opening another chat.
- **A failed reply in the transcript:** a muted line under the comment says "Attached: the error and its ref b6a60df7-…", so it's visible what gets sent.
- **On success:** the toast "Reported 👎 for this chat"; the form closes and the button reads "Reported 👎". Reporting again replaces the rating (same score id, §5.2).
- **On failure:** a toast with the error, and the form stays open.
- **While a reply streams,** the button stays enabled, and the error attached is whatever the transcript shows at click time.
- **The "Reported" state** is remembered only in the running app (per session id). After a restart the button reads "Report this chat" again; rating again overwrites the earlier score.

**Settings → Langfuse** (a new section below Agent computer):
- Fields: **Host** (default `https://cloud.langfuse.com`), **Public key**,
  **Secret key** (password field; shows "set" when stored, never the value).
- **Test** calls `GET /api/public/projects` and shows the project name.
  **Save** stores the values. **Clear** removes the keys.

## 4. Data sent

One score per chat (`POST {host}/api/public/scores`, body is an array of one):

| Field | Value |
|---|---|
| `id` | `pibot-chat-feedback-<sessionId>`: the idempotency key, so re-rating updates |
| `sessionId` | the kagent session id (= A2A `contextId`) |
| `name` | `user_feedback` |
| `dataType` | `BOOLEAN` |
| `value` | `1` for 👍, `0` for 👎 |
| `comment` | the optional comment, trimmed, at most 2000 characters |
| `metadata` | `agent` (`ns/name`), `harness`, `modelConfig`, `revision`, `sessionName`, `error` (failure text, ≤ 1000 chars), `errorRef` (parsed `ref: <uuid>`), `app: "pi-bot"`, `appVersion` |
| `timestamp` | now, RFC 3339 |

`source` is left out (it defaults to `API`). No `traceId`: a session score
needs only `sessionId`.

The API answers `202` when the score is accepted and `207` (with rejected
counts) when part of the batch failed. `207` with any rejection, and every
`4xx`/`5xx`, is reported as an error with Langfuse's message. There is no
automatic retry: the user can click again, and the fixed `id` makes a repeat
safe.

## 5. Design

### 5.1 Frontend (`app.js`)

- `renderActivity` appends a `feedbackRow()` after the info `dl`.
- `feedbackRow` reads `state.sessionId`, the `panel.feedback[sessionId]`
  memory, and `settings.langfuseKeySet` (from `Settings()`).
- On send: `api("ReportSession", ns, name, sessionId, up, comment, errorText)`.
  `errorText` is the text of the last `.failed` block in the transcript, or
  "". The frontend sends no other content.
- Re-render on chat switch (`renderComputer` already runs then).

### 5.2 Go (`internal/desktop`, `internal/feedback`)

- `internal/feedback`:
  - `Client{Host, PublicKey, SecretKey, HTTP *http.Client}`
  - `Score(ctx, Score) error`, `Project(ctx) (string, error)`
  - `Score` mirrors the table in §4.
  - Basic auth with the key pair; 10 s timeout.
  - `ErrorRef(text) string` extracts `ref: <uuid>`.
- `Service.ReportSession(ns, name, sessionID string, up bool, comment, errorText string) error`:
  - Checks the session belongs to that agent (one `GetSession`).
  - Fills `harness`, `modelConfig` and `revision` from its agent list (no
    extra call when cached).
  - Builds the score and sends it.
  - The keys never cross into JS.
- `Service.TestLangfuse(host, publicKey, secretKey string) (string, error)`
  and `SaveLangfuse(host, publicKey, secretKey string, clear bool) (SettingsView, error)`:
  - An empty secret keeps the stored one, like `SaveAgentComputer`.
  - Both hold `saveMu`.
- `SettingsView` gains `langfuseHost`, `langfusePublicKey` and
  `langfuseKeySet bool`. The secret is never returned.

### 5.3 Settings file

`internal/settings` gains `LangfuseHost`, `LangfusePublicKey` and
`LangfuseSecretKey`. They are written the same way as the agent computer
token: 0600 file, 0700 dir, atomic rename.

### 5.4 Linking scores to traces (optional cluster step)

kagent tags its spans with `gen_ai.conversation.id = <session id>`
(`go/harness/runtime/a2a/tracing.go`). Langfuse reads a session only from
`langfuse.session.id` or `session.id`. So today the traces are **not** grouped
under that session in Langfuse:
- The score is still stored, and it's filterable by name and value with its
  session id.
- But the Langfuse session page shows no traces next to it.

To link them, add a `transform` processor to `observability/langfuse-otel`
(contrib 0.141 includes it):

```yaml
processors:
  transform/session:
    trace_statements:
      - context: span
        statements:
          - set(attributes["session.id"], attributes["gen_ai.conversation.id"]) where attributes["gen_ai.conversation.id"] != nil
```

It goes in the `traces` pipeline before `batch`. Caveats:
- It's a live cluster change: diff, then the user's OK (AGENTS.md §7).
- Inferred: only spans kagent's harness runtime starts carry the attribute.
  Spans from other runtimes (Claude Code, Codex, pi-go) may not, so their
  traces stay unlinked.
- It applies only to new traces.

## 6. Security and privacy

- **Third party.** Langfuse Cloud already receives full traces (prompts, tool
  output). This adds the comment and the error text the user can see on
  screen, nothing from `backup/`.
- **Keys.** The secret key lives only in the 0600 settings file and in Go
  memory. `Settings()` returns `langfuseKeySet`, never the key. The keys are
  sent only to the configured Langfuse host, over https only (an `http://`
  host is rejected unless it's `localhost`).
- **Logs.** No logging of comment or error text, only "feedback sent for
  <session id>".

## 7. Test plan

- `internal/feedback`, with an `httptest` server:
  - Body shape (array, BOOLEAN, `id`, `sessionId`, metadata) and Basic auth.
  - 202 is success; 207 with a rejection is an error; 401 is an error with
    its message.
  - `ErrorRef` on the screenshot's message; http host refused.
- `internal/desktop`:
  - `ReportSession` with a fake kagent client and Langfuse server: metadata
    filled; a session from another agent is refused.
  - Settings round trip keeps the secret and never returns it.
- `internal/settings`: the new fields persist at 0600.
- Manual, in the app:
  - Set keys and run Test.
  - 👎 the "prompt is too long" chat with a comment.
  - In Langfuse → Scores, find `user_feedback = false` with the session id,
    the error ref and the revision.
  - 👍 the same chat: the score flips, still one row.

## 8. Rollout and rollback

- App only: `make app`, set keys in Settings. Without keys the button stays
  disabled, so nothing changes for anyone who doesn't configure it.
- §5.4 is a separate, optional cluster change. Rollback: restore the
  ConfigMap backup and restart the collector.

## 9. Decisions (user, 2026-11-15)

1. Store: Langfuse session score (kagent has no feedback API, §1).
2. Score name: `user_feedback`.
3. Contents: optional comment, the error and its ref, agent + harness + model + revision.
4. The comment box opens for both 👍 and 👎, with Skip. Changed later that day (user): one "Report this chat" button beside Checkpoint and Clone chat; the form picks the thumb, and Skip became Cancel, since Send without a comment does what Skip did.
5. §5.4: prepare it and show the diff first. The config was validated with
   `otelcol-contrib 0.141.0 validate` on k3s. Backup:
   `/tmp/langfuse-otel-cm.before-session-id.yaml` on k3s; new ConfigMap:
   `/tmp/langfuse-otel-cm.new.yaml`. Apply = `kubectl apply` of that file plus
   `kubectl -n observability rollout restart deploy/langfuse-otel`.

## 10. As built

- `revision` in the metadata is the session's prepared revision
  (`GetSession`), falling back to the agent's latest one; it is more exact
  than the panel's Revision row, which shows the latest.
- `appVersion` is the git revision Go stamps into the build (`-dirty` when
  built from a modified tree), since the app has no version variable.
- The error comes from the transcript's last failed reply (`.msg.failed`).
  Failures loaded from history are not marked failed (`internal/chat` has no
  such flag), so after reopening a chat the error is attached only if it
  happened in this run of the app.
- Settings has **Clear keys**, which removes both keys.
- `error_mode: ignore` in the transform keeps a bad span from dropping the
  batch; it only sets `session.id` when the span has none.

## 11. Upstream

kagent removed its Feedback service in kagent-dev/kagent#2685 (2026-09-03,
"remove unused legacy services": no caller at the time). `main` at eb42f64
(2026-11-13) still has none. Asked to restore it in
[kagent-dev/kagent#3682](https://github.com/kagent-dev/kagent/issues/3682)
(2026-11-15). Until then the app uses Langfuse (the user's decision, 2026-11-15; the
prompt-library workaround was not taken). If the service lands, a new spec
moves ratings to it and keeps Langfuse as an optional add-on.
