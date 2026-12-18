# 005 Desktop service (Go side of the app)

> **Changed by [113](../113-kagent-profiles/design.md) (2026-11-16):** `SaveSettings` and `TestEndpoint` are replaced by `Profiles`, `SaveProfile`, `RemoveProfile`, `UseProfile` and `TestProfile`. `settings.Settings.KagentURL` is migrated into a profile. `Endpoint` is now `SetEndpoint(url, rt)`, `SettingsConfig.Dial` takes a transport, and `Status` gains `profile`, `proxy` and `source`. The sections below on the single endpoint describe the code before 113.

Status: Implemented
Updated: 2026-11-15
Covers:
- [internal/desktop](../../internal/desktop/) (`desktop.go`, `stream.go`, `panel.go`, `settings.go`, `computer.go`)
- [internal/settings](../../internal/settings/)
- [internal/cronphrase](../../internal/cronphrase/)

This is an as-built spec. It describes what the code does on 2026-11-14, not what it should do. Anything inferred is marked "inferred". Disagreements with other docs are listed under "Open questions". Related: [docs/DESIGN.md](../../docs/DESIGN.md) D7 (streaming), D11 (endpoint is a setting), D12 (agent panel); [docs/ARCHITECTURE.md](../../docs/ARCHITECTURE.md); the chat-flicker RCA (2026-11-14) (chat flicker, 2026-11-14). The Wails main, tray, windows and the frontend are covered by spec 006 and are not described here.

Extended by [102](../102-adk-agent-avatars/design.md): bound methods `SetAvatar(namespace, name, avatar)` (validates, writes, emits `agents`) and `AvatarOptions()`.

Extended by [100](../100-schedules-in-agent-panel/brief.md): the agent panel has a Schedules tab (upcoming with cron, prompt and Run now; recent runs); the sidebar Schedules view and the tray item are gone; `Upcoming` carries `cron` and `prompt`.

Extended by [103](../103-agent-computer-split-view/design.md): bound method `AgentComputerTicket()`. Also in the code and listed below: `CheckpointSession` and `CloneSession` (the agent panel's sandbox row) and `SessionComputer` returning the actor and checkpoints.

## 1. Context and problem

The desktop app is a Wails v3 webview. The frontend is plain JavaScript with no types and no build step (D8), so every decision that can live in Go does. `internal/desktop` is that Go layer. It holds no UI code and does not import Wails. It wraps a kagent client (the `API` interface) and exposes plain methods that Wails binds to JavaScript. Live chat progress goes out through an injected `emit(name, data)` function, so the whole package is tested with fakes and no window.

The service has these jobs:

- Turn kagent data into JSON the UI can `map` over without null checks.
- Render Markdown to HTML in Go.
- Run a chat turn in the background and stream it as events without flicker (D7).
- Supply the agent panel (Activity, Computer, Library) from the data kagent really has (D12).
- Hold the editable kagent endpoint (D11), and two agent computer preferences stored beside it ([007](../007-agent-computer/design.md)).

`internal/settings` stores the endpoint and the agent computer URL and token in a JSON file and validates URLs. `internal/cronphrase` turns a cron expression into short English for the panel.

## 2. Goals and non-goals

Goals:

- One bound `Service` whose methods are thin, time-limited wrappers over `API`.
- Every list method returns `[]`, never JSON `null`.
- A streamed reply produces few, stable HTML snapshots, and the last one is exact.
- The endpoint can be tested and switched at runtime without a restart.

Non-goals:

- Window, tray, notifications, the `alert` and `open-*` events, `endpoint()` precedence code, and the frontend. These are in `cmd/pibot` (spec 006). The boundary is described in section 5.
- The kagent API client, gRPC-Web, A2A mapping (`chat.Map`), and the watcher poll loop. They are used here but belong to other specs.
- Auth. The service passes no identity; the client adds `KAGENT_TOKEN` if set.
- Any retry. No method retries a failed call.

## 3. User-visible behaviour (as far as Go decides it)

- Chats with no stored name are titled from their first user message: whitespace collapsed, first 20 runes, then `...` if longer (`chat.Title`). A new chat is created with the same title. A first message never changes a title once derived.
- A reply streams as `chat` events. Half-written list markers or table delimiters at the end of the text never flash as a different block. When the reply ends, the UI gets the exact final text.
- Stop shows the message `Stopped.` as the turn's error.
- The agent panel lists upcoming schedules in English ("Weekdays at 11:00"), active ones first. Recent runs are the newest 20 across the agent's schedules.
- Library shows links, files and media from the agent's 15 most recently updated chats, newest first, with duplicates removed. Screenshots that tools returned are media items that carry an inline image (at most 30 kept, the newest).
- The Computer line shows the chat's Substrate runtime state as an upper-case word (`READY`, `SUSPENDED`, `CREATING`, `FAILED`, `DELETING`, `DELETED`). The words "Awake", "Asleep" are chosen by the frontend (`cmd/pibot/frontend/app.js:399`). The panel's "Agent computer" card and its viewer are in [007](../007-agent-computer/design.md).
- Settings: test a URL without switching, save and switch at once, or reset to the default. Saving the endpoint keeps the agent computer URL and token. The agent computer URL and token are saved by a separate method ([007](../007-agent-computer/design.md)).

## 4. Design

### 4.1 Construction and dependencies

`New(api API, url string, w *watch.Watcher, emit func(string, any)) *Service`

- `url` is the endpoint in use, shown by `Status` and `Settings`.
- `w` is the alert source. `Alerts` and `MarkRead` call it directly; a nil watcher panics there (inferred: tests always pass `watch.New(nil, nil)`).
- `emit` is called from any goroutine. `New` does not guard against a nil `emit`.
- A goldmark instance with `extension.GFM` is built once.

`API` is the interface the service needs from the kagent client: `User`, `Agents`, `Sessions`, `DeleteSession`, `History`, `CreateSession`, `Send`, `Cancel`, `SetGroup`, `SetAvatar`, `Schedules`, `SetPaused`, `Trigger`, `Executions`, `SessionInfo`, `Checkpoints`, `CreateCheckpoint`, `WaitCheckpoint`, `ForkSession`, `RenameSession`. Signatures are in the `API` interface in `desktop.go`.

`SaveSettings` and `SaveAgentComputer` hold a second mutex, `saveMu`, around their load-modify-save of the settings file, so the main and Settings windows can't lose each other's change. Concurrency state, all behind one mutex: the map of running turns keyed by message id, the cache of derived chat titles keyed by session id, the endpoint URL, and the settings config.

Timeouts: every method uses a context with a 30 second timeout, except `Send` (stream: 30 minutes), `Library` (1 minute), and `TestEndpoint` (15 seconds). There is no per-call retry.

Wails serializes a returned `error` as a rejected JS promise. Methods that return a value and an error return the value as well in a few places (noted below); the frontend sees only the rejection.

### 4.2 Bound methods

JSON field names are those in the struct tags. `kagent.*` and `chat.*` shapes come from the other packages.

| Method | Calls | Returns (JSON) | Errors |
|---|---|---|---|
| `Status() Status` | `API.User` | `{url, user, error?}`. `url` is the current endpoint. On failure `error` holds the message, and `user` is whatever `User` returned alongside the error (`""` for the real client). | Never rejects. |
| `Agents() ([]kagent.Agent, error)` | `API.Agents` | Array of agents, `[]` if none. | The client error. A nil slice is still turned into `[]`, even with an error. |
| `MoveAgent(namespace, name, group string) error` | `API.SetGroup`, then `emit("agents", nil)` | none | Returns the client error and emits nothing on failure. |
| `SetAvatar(namespace, name, avatar string) error` | `mascot.Validate`, `API.SetAvatar`, then `emit("agents", nil)` | none | A validation error (`""` is allowed, meaning the default) or the client error, with nothing emitted. See [102](../102-adk-agent-avatars/design.md). |
| `AvatarOptions() mascot.Options` | none | `{shapes, colours}` | none |
| `Sessions(namespace, name string) ([]kagent.Session, error)` | `API.Sessions`, then `API.History` for unnamed chats | Array of `{id, name, state, updatedAt}`, `[]` if none. | A list error is returned with the (possibly empty) slice and no naming. History errors are swallowed. |
| `DeleteSession(id string) error` | `API.DeleteSession` | none | The client error. |
| `History(namespace, name, sessionID string) ([]Rendered, error)` | `API.History`, then Markdown per message | Array of `chat.Message` fields plus `html`. Never `null` on success (`[]` if empty). | The client error, with a nil result. |
| `Markdown(text string) string` | none | HTML string | Returns `""` if conversion fails. |
| `Send(namespace, name, sessionID, text string) (Turn, error)` | see 4.3 | `{sessionId, messageId}` | `message is empty` when `text == ""` (whitespace-only text is accepted). A `CreateSession` error is returned, nothing is started. |
| `Stop(messageID string) error` | `API.Cancel` | none | See 4.3. |
| `Schedules() ([]kagent.Schedule, error)` | `API.Schedules` | Array, `[]` if none | The client error. |
| `SetPaused(id string, paused bool) (kagent.Schedule, error)` | `API.SetPaused` | The updated schedule | The client error. |
| `RunNow(id string) (kagent.Execution, error)` | `API.Trigger` with a new request id | The execution | The client error. |
| `Executions(scheduleID string) ([]kagent.Execution, error)` | `API.Executions(…, 20)` | Array of at most 20, `[]` if none | The client error. |
| `Log(message string)` | `log.Printf("ui: %s", message)` | none | none |
| `Alerts() []watch.Alert` | `Watcher.Alerts()` | Array of `{id, agent, schedule, state, sessionId, summary, at, read}`, `[]` if none. The watcher's last poll error is dropped. | none |
| `MarkRead(id string)` | `Watcher.MarkRead(id)`, then `emit("alerts", unread)` | none | none. `id == ""` marks all read. |
| `AgentPanel`, `SessionComputer`, `CheckpointSession`, `CloneSession`, `Library` | see 4.6 | see 4.6 | see 4.6 |
| `Settings`, `TestEndpoint`, `SaveSettings`, `ConfigureSettings` | see 4.8 | see 4.8 | see 4.8 |
| `SaveAgentComputer(url, token string) (SettingsView, error)` | `settings.Load`, `settings.Save` | The new `SettingsView` | Stores the agent computer viewer URL and token. Owned by [007](../007-agent-computer/design.md). |
| `AgentComputerLink(svc) (string, error)` | `settings.Load` | The viewer URL with the saved token in its fragment | Fails if no token is saved. Since 2026-11-15 package function `desktop.AgentComputerLink(svc)`, not a Service method, so Wails doesn't bind it and the webview can't call it (2026-11-15); only `cmd/pibot` uses it. Owned by [007](../007-agent-computer/design.md). |
| `AgentComputerTicket() (ComputerTicket, error)` | `settings.Load`, then `POST <viewer URL>/ticket` with `Authorization: Bearer <token>` (30 second timeout, the first call may wake the computer) | `{wsUrl, ticket, control}`: `wsUrl` is the viewer URL with `https` turned into `wss` (`http` into `ws`) plus `/ws/screen`; `ticket` is single use; `control` is false when desktop-gw runs view-only. The token is not in the result. | `no agent computer token yet: add it in Settings`; a viewer URL that is not http(s); a non-200 answer (`agent computer ticket: <status> <first 200 bytes>`); an empty ticket. Owned by [103](../103-agent-computer-split-view/design.md). |
| `AgentComputerStatus`, `WakeAgentComputer`, `SleepAgentComputer` (each returns `(ComputerStatus, error)`) | `GET /computer/status`, `POST /computer/wake`, `POST /computer/sleep` with the saved token | `{state, sandboxId?, runtimeState?, expiresAt?, idleSleep?}` | no token; a 404 means no sleep/wake control. Timeouts 15 s, 4 min, 2 min. Owned by [101](../101-agent-computer-in-substrate/design.md). |

Notes:

- `Rendered` is `chat.Message` embedded plus `html`. `chat.Message` is `{id, role, text, author?, time, tool?, files?}`, where `tool` may carry `server` and `images` (spec 003). The images are sent to the UI as they are. The HTML is rendered from `text` for every message, including tool messages (their text is usually empty, so the HTML is `""`).
- `Sessions` fills missing names (section 4.4). The returned `state` and `updatedAt` are the client's values.
- `RunNow` uses a fresh UUID v4 (random, version and variant bits set) as the request id. The id is not stored.
- `ConfigureSettings` is not a UI call in practice: `main` calls it once at start. It is exported, so Wails binds it too (inferred; spec 006 may restrict this).

### 4.3 Chat turn: `Send` and `Stop`

`Send(namespace, name, sessionID, text)`:

1. Reject `text == ""`.
2. Make a message id (UUID v4 string).
3. If `sessionID == ""`, call `CreateSession(agent, requestID = messageID, name = chat.Title(text))` with a 30 second timeout. On error return it. Otherwise continue with the new id.
4. Create a context with a 30 minute timeout. Register the turn (cancel func, agent, empty task id) under the message id.
5. Start one goroutine and return `Turn{sessionId, messageId}` at once. Nothing is emitted before the first stream item.

The goroutine ranges over `API.Send(ctx, agent, sessionID, messageID, text)`. For each item:

- **Error item.** Emit one `chat` event `{messageId, error, done: true}` and stop. The message is the error text, or `Stopped.` when `ctx.Err() == context.Canceled`. A 30 minute timeout yields the raw error text, not `Stopped.` (inferred from the code: only `Canceled` is tested). Text held back by `stabilize` is not flushed on error.
- **`task` event.** Record `event.taskId` on the turn (needed by Stop). The event is then emitted like any other.
- **`delta` event.** Pass part id, text and append flag to the part stream (4.5). If it says the UI already shows this text, the event is dropped (nothing emitted). Otherwise the event is emitted with `html` set to the Markdown of the text to render.
- **Other kinds** (`status`, `tool`, `completed`, `failed`, `input-required`): emitted unchanged, `html` empty.
- `done` is `event.Terminal()`: true for `completed`, `failed`, `input-required`.

On a terminal event the service first emits, for every part whose last rendered text differs from its full text, an extra event `{messageId, event: {kind: "delta", partId}, html: <full text rendered>, done: false}`. The order of these extra events across parts is unspecified, because `finish()` returns a Go map and the loop ranges over it (a single-part reply is not affected). Then it emits the terminal event itself with `done: true`. The goroutine then ends.

If the stream ends with no terminal event and no error, the goroutine exits silently and emits nothing (inferred from the loop; no test). In all cases the context is cancelled and the turn is removed from the map when the goroutine returns.

`Stop(messageID)`:

- Unknown or finished message id: returns nil, does nothing.
- Task id known: calls `API.Cancel(agent, taskId)` with a 30 second timeout. On error it cancels the local context anyway and returns the error. On success it cancels the local context.
- Task id not yet known (no `task` event arrived): cancels the local context only. The server task is not cancelled in that case.

Cancelling the local context makes the stream yield an error, so the UI then receives the `Stopped.` event from step "Error item". `Stop` itself emits nothing.

### 4.4 Chat names

`nameSessions` runs for `Sessions` (and inside `Library`). For each session with an empty name:

- If the title cache has the session id, use it.
- Otherwise call `History`, take the first message with role user and non-blank text, and set the name to `chat.Title(text)`. Store the result in the cache under the session id.

Details:

- At most 4 history reads run at once. All share the caller's context (30 seconds for `Sessions`, 1 minute for `Library`).
- A `History` error leaves the session unnamed and caches nothing, so it is retried on the next call.
- A session with history but no user text is cached with an empty name and is never retried during the process lifetime.
- The cache is in memory only and is never evicted.
- A session that already has a name is never touched and never cached.

### 4.5 Streaming: hold-back and snapshot de-dup

Why: see the RCA (chat flicker, 2026-11-14) and D7. A reply arrives as about 25 appends, then the same full snapshot twice (once as an `append: false` artifact update, once in the final task).

Per turn the service keeps, for each reply part id: the full text so far, the text last sent as Markdown source, and the arrival order of part ids (which no caller can observe, see `finish()`).

`add(part, text, append)`:

1. Update the full text: append when `append` is true, else replace.
2. Compute `stabilize(full)`.
3. If it equals what was last sent for that part, report "skip". Otherwise remember it and return it for rendering.

`stabilize(text)` (live updates only):

- Take the last line (after the final `\n`, or the whole text if there is none).
- If that line is not blank and matches `^\s*(?:[-=*_+#>|:`~]+|\d+[.)]?)\s*$`, return the text without that line (everything up to and including the last `\n`; `""` if there was no newline).
- Otherwise return the text unchanged.

The pattern means: a run of marker characters (`- = * _ + # > | : `` ` `` ~`), or digits with an optional `.` or `)`. Examples with invented text: `Intro\n-` gives `Intro\n`; `Title\n==` gives `Title\n`; `| a |\n|--` gives `| a |\n`; `Steps:\n2.` gives `Steps:\n`; `Intro\n- item`, `done\n` and `no newline` are unchanged; a line such as `42` (digits only) is held back, and so is a lone `-` with no earlier newline (result `""`). Only the last line is examined, so a marker-only line followed by a newline is no longer held back.

`finish()`, called once at a terminal event: for each part, compare the full (not stabilized) text with what was last sent. Return a map of part id to full text for the parts that differ. The walk follows arrival order, but the returned map has no order. A second call returns nothing, because the full text is then recorded as sent.

Effect on the wire: duplicate snapshots produce no event. A held-back marker produces no event until more text arrives. The final text is always delivered before the terminal event. Rendering uses the whole text each time, not a diff. The frontend patches the DOM (D7); that half is not in this spec.

### 4.6 Agent panel

#### AgentPanel(namespace, name) (Panel, error)

Returns `{runs: [...], upcoming: [...]}`; both are `[]` when empty.

1. Call `API.Schedules` (30 second timeout). On error return a zero `Panel` (both slices nil) and the error; the frontend sees only the rejection.
2. Keep schedules whose `agent` reference equals `{namespace, name}` exactly.
3. `upcoming` has one item per kept schedule: `{id, name, when, timeZone, paused, nextRun, cron, prompt}`. `when` is `cronphrase.Describe(cron)`; `cron` is the raw expression and `prompt` the full prompt, for the expanded row in the agent panel's Schedules tab ([100](../100-schedules-in-agent-panel/brief.md)). `nextRun` is a time; the zero time (`0001-01-01T00:00:00Z`) when the schedule has none.
4. Sort `upcoming`: active before paused; then earlier `nextRun` first; then by name. The sort is stable. A schedule with no next run has the zero time, so it sorts before every schedule that has one.
5. For each kept schedule, concurrently, call `Executions(scheduleId, 10)`. An error for one schedule is ignored; its runs are missing.
6. `runs` merges all executions as `{schedule (name), sessionId?, state, manual?, at, failure?}`, where `at` is the execution's creation time. Sort newest first (not stable, so equal times may swap) and keep the first 20.

`state` is the execution state string from kagent (`SUCCEEDED`, `FAILED`, `TIMED_OUT`, or an in-progress value). The service does not interpret it.

#### SessionComputer(sessionID) (Computer, error)

Calls `API.SessionInfo` and returns `{sessionId, state, actor, checkpoints}`. The state is the Substrate runtime state with the `RUNTIME_STATE_` prefix removed. The client doc lists `CREATING`, `READY`, `SUSPENDED`, `FAILED`, `DELETING`, `DELETED`. `actor` is the sandbox, the Substrate actor `session-<id>`. `checkpoints` comes from `API.Checkpoints`, newest first. On a `SessionInfo` error `state` is `""` and the error is returned; a `Checkpoints` error is returned together with the state and actor. There is no sleep or wake call, because the k3s controller answers `SuspendSession` and `ResumeSession` with Unimplemented (checked 2026-11-14, per the code comment).

#### CheckpointSession(namespace, name, sessionID) (kagent.Checkpoint, error)

Timeout 2 minutes. `API.CreateCheckpoint` with a new request id (the client reads the chat's newest task id as the expected head), then, if the checkpoint is `CREATING`, `API.WaitCheckpoint`. A state other than `READY` is an error (`checkpoint <state>: <failure>`). Used by the Checkpoint button.

#### CloneSession(namespace, name, sessionID, title) (string, error)

Timeout 2 minutes. `CheckpointSession`, then `API.ForkSession` from that checkpoint with a new request id, then `API.RenameSession` to `<title> (clone)` (`Chat` when the title is blank). A rename error is ignored (the fork exists; the id is returned). The new name is cached in the derived-title map. Returns the clone's session id so the UI can open it. Used by the Clone chat button.

#### Library(namespace, name) ([]LibraryItem, error)

Timeout: 1 minute for the whole call.

1. `API.Sessions`. On error return `nil` and the error.
2. Sort sessions by `updatedAt` newest first; keep the first 15.
3. Name unnamed sessions (4.4).
4. Read `History` for each kept session, 4 at a time. A history error drops that session silently.
5. Extract items per session (below), merge in session order, drop duplicates, then stable-sort by time, newest first. The result is `[]` if there are none.

Item: `{kind, name, url?, path?, via?, sessionId, chat, at, image?}`. `image` is a `data:<mediaType>;base64,<data>` URL, set only for tool screenshots. A private `id` field (not serialized) joins the duplicate key.

- `kind` is `link`, `file` or `media`.
- `chat` is the session's name after step 3. `at` is the message time, or the session's `updatedAt` if the message time is zero.
- Duplicate key: kind, URL, path, name and the private `id` joined. The first one kept in session order wins (the most recently updated session).
- Image cap: after the time sort, only the first 30 items that have an `image` are kept (`libraryImages`); items without an image are not limited by this.

Extraction, per message in order:

| Source | Kind | Name | Fields | `via` |
|---|---|---|---|---|
| Each file part | `media` if media type starts with `image/` or `video/`, or the extension (case-insensitive) is `.png .jpg .jpeg .gif .webp .svg .mp4 .mov .webm .mp3 .wav`; else `file` | file name | `url` | `file part` |
| Each image of a tool message (any tool) | `media` | `Screenshot from <tool name>` | `image` (data URL), no `url` or `path`; `id` = call id and `#` and the image index | the tool name |
| A tool message whose tool name is `Write`, `Edit`, `MultiEdit`, `NotebookEdit`, `write_file` or `create_or_update_file`, when its args parse as a JSON object | `media` by extension, else `file` | base name of the path | `path` from the first non-empty string among `file_path`, `notebook_path`, `path` | the tool name |
| Each `http://` or `https://` match in the text, any role | `media` by extension of the URL, else `link` | URL without scheme and trailing `/` | `url`, after trimming trailing `. , ; : ! ? * _` | `mentioned` |
| Each workspace path in agent-role text | `media` by extension, else `file` | base name | `path` | `mentioned` |

- A screenshot's name is the same for every call of one tool; the `id` keeps the items apart, so two calls give two items.
- URL pattern: `https?://` followed by characters other than whitespace, `< > ( ) [ ] " ' `` ` ``.
- Path pattern: a path starting with `/data/`, `/workspace/`, `/home/` or `/tmp/`, made of `[\w.@+-]` segments (word characters, `.`, `@`, `+`, `-`), ending in a file name with an extension of 1 to 8 letters or digits followed by a word boundary. It must be preceded by start of text, whitespace, `(`, `[`, a backtick, `'` or `"`. A path with no extension does not match.
- A message with empty text only yields file-part and tool items.
- Media detected by URL extension checks the full URL including any query string, so a URL ending `.png?x=1` is a `link` (inferred from `path.Ext`).

kagent has no workspace file API, so a file item cannot be opened as a file. The UI opens the chat it came from (spec 006).

### 4.7 Markdown rendering

`Markdown(text)` renders with goldmark and the GFM extension (tables, strikethrough, task lists, autolinks). It is called per message in `History` and per update in `Send`.

- Raw HTML in the source is not passed through. The goldmark default renderer is used without the unsafe option, so raw HTML blocks and inline HTML (including HTML comments and tags inside table cells) become the comment `<!-- raw HTML omitted -->`; the text between inline tags is kept. A link with a dangerous scheme gets an empty `href` (`[x](javascript:alert(1))` gives `<a href="">x</a>`). Image sources of the form `data:image/png;base64,...` are kept. This was confirmed with a throwaway program on 2026-11-14 (goldmark v1.8.7); no test in this repo checks it.
- Fenced code produces `<pre><code class="language-<lang>">`. The frontend finds Mermaid diagrams by the class `language-mermaid`. This is a tested contract.
- Conversion errors return `""`.
- Output has no sanitizer beyond goldmark's defaults.

### 4.8 Settings

#### File

`settings.Path()` is `<os.UserConfigDir()>/pi-bot/settings.json`. On macOS that is `~/Library/Application Support/pi-bot/settings.json`. If the config dir cannot be found, `Path` returns the error; `main` logs it and runs without a settings path (so settings are unavailable, below).

Schema (JSON, indented 2 spaces, trailing newline):

```json
{
  "kagentUrl": "https://kagent.example.ts.net",
  "agentComputerUrl": "https://agent-computer.example.ts.net",
  "agentComputerToken": "<secret, never shown>"
}
```

Each key is omitted when empty, so a reset file with no agent computer values is `{}`. Empty means "use the default". Unknown keys are ignored on load and lost on save. `Load` and `Save` use a plain `Settings` struct with these three string fields (`KagentURL`, `AgentComputerURL`, `AgentComputerToken`). The agent computer keys, their default URL (`settings.DefaultAgentComputerURL`) and the token handling are specified in [007](../007-agent-computer/design.md).

- `Load(path)`: a missing file gives empty settings and no error. A read error is returned. Invalid JSON returns `settings <path>: <json error>` with empty settings.
- `Save(path, s)`: creates the directory (`MkdirAll`) and sets it to 0700 (also an existing one), writes a fresh temp file from `os.CreateTemp` in the same directory (mode 0600, so a leftover temp file with wider permissions is never reused), fsyncs it, then renames it over the file; on any error the temp file is removed (`TestSaveTightensModes`, since 2026-11-15).

#### NormalizeURL(raw) (string, error)

Input is trimmed, then checked in this order. The first failing rule gives the error:

| Condition | Error text |
|---|---|
| empty, or fails `url.Parse` | `enter a URL such as https://kagent.<tailnet>.ts.net` |
| scheme not `http` or `https` (scheme is lower-cased by the parser; `kagent.ts.net` without a scheme fails here) | `the URL must start with https:// or http://` |
| no host | `the URL has no host name` |
| has user info, query or fragment | `leave out credentials, query and fragment` |
| result ends with `/api` (after trailing `/` removal) | `give the kagent UI address without /api; pi-bot adds it` |

On success it returns the parsed URL's string form with trailing `/` characters removed. A path prefix is kept (`https://host/prefix/` becomes `https://host/prefix`). Hosts with ports are allowed, and the host case is kept. Edge cases from `net/url` (checked 2026-11-14): `127.0.0.1:18083` fails `url.Parse`, so it gets the first error text; `localhost:8080` parses with scheme `localhost`, so it gets the second; a bare `https://host?` passes and is returned as `https://host?` because the empty query is not detected.

#### Endpoint precedence at launch

Decided in `cmd/pibot` (`endpoint()`), recorded here because the settings file feeds it. First match wins:

1. `-url` flag, source `flag`.
2. `PIBOT_KAGENT_URL` environment variable, source `env`.
3. `kagentUrl` in the settings file, if it loads and is non-empty, source `settings`. A load error is logged and skipped.
4. `kagent.DefaultURL` (`http://kagent-api.localhost:8080`), source `default`.

Flag and environment values are used as given. They are not passed through `NormalizeURL`. Only values saved through `SaveSettings` are normalized.

#### Service methods

`SettingsConfig` (set once by `main` through `ConfigureSettings`): `Path` (file), `Source` (flag, env, settings or default), `Default` (default URL), `Dial func(url) API` (a client for another URL).

- `Settings() SettingsView`: `{kagentUrl, source, default, path, agentComputerUrl, agentComputerTokenSet}`. `kagentUrl` is the URL in use (from `New`, then from `SaveSettings`). The last two fields are read from the settings file on every call (a load error is ignored): the saved URL or the default, and whether a token is saved (the token itself is never returned). With no path they read as the default URL and `false`. Before `ConfigureSettings`, `source`, `default` and `path` are empty strings, but `kagentUrl` is still filled. `main` calls `ConfigureSettings` only when `settings.Path()` succeeded, so `Dial` is nil whenever `Path` is empty.
- `TestEndpoint(url) Status`: normalizes the URL. On a normalize error it returns `{url: <input as given>, error}`. With no `Dial` configured it returns `{url: <normalized>, error: "settings are not available"}`. Otherwise it calls `User` through `Dial(url)` with a 15 second timeout (`main`'s `Dial` is `kagent.NewScoped`, so `KAGENT_TOKEN` goes only to the startup endpoint's host or the default one, never to another URL typed here) and returns `{url: <normalized>, user, error?}`. It never switches the endpoint, never writes the file, and never rejects.
- `SaveSettings(url) (SettingsView, error)`:
  1. If `Path` is empty return `settings are not available`.
  2. If `url == ""`, use `Default` with source `default`. Otherwise normalize it (errors as above, including for whitespace-only input) with source `settings`.
  3. Load the file, set `kagentUrl` to `<url>` for source `settings` or clear it for a reset, and save the file (the agent computer values are kept). A load error (for example invalid JSON) or a save error is returned and nothing else changes.
  4. If the service's `API` also implements `Endpoint` (`SetURL(string)`), call it. The real `kagent.Client` does, and the watcher and the tray share that client, so they follow. A fake without `SetURL` is not switched.
  5. Update the in-memory URL and source, emit `settings` (no payload), return the new view.

If a flag or environment value was used at launch, a saved setting changes the running app at once but is overridden again at the next launch.

### 4.9 cronphrase

`Describe(cron string) string` gives English for fixed-time schedules and otherwise `cron <expr>` (the trimmed input, never a guess). It ignores time zone; the panel shows the zone separately.

Accepted input: exactly 5 whitespace-separated fields; field 4 (month) must be `*`.

- Minute: one integer 0-59. Lists, ranges and steps (`*/15`) are not accepted.
- Hour: a comma list of integers 0-23. Each becomes `HH:MM` (zero-padded), in the order written, duplicates kept.
- Times are joined: one as is; two as `A and B`; three or more as `A, B and C` (no Oxford comma).
- Day-of-month set, day-of-week `*`: `Monthly on day <d> at <times>`, with `d` a single integer 1-31. No check against short months.
- Day-of-month set and day-of-week not `*`: raw.
- Day-of-month `*`, day-of-week:
  - `*` gives `Every day`.
  - `1-5` or `MON-FRI` gives `Weekdays`.
  - `6,0`, `0,6`, `6-7`, `SAT,SUN` give `Weekends`.
  - Otherwise a comma list of integers 0-7 gives day names in the written order (0 and 7 are `Sundays`), joined as above. Any non-integer (for example `MON`, `1-3`) gives raw.
- The result is `<days> at <times>`.

Other output shapes: a repeated day or hour is repeated in the phrase (`1,1` gives `Mondays and Mondays`); the raw form keeps interior whitespace of the input (only the ends are trimmed) and an empty input gives `cron ` (inferred from the code). Examples (from the test table, which has twelve cases; the two not repeated below are `0 8 * * 1` gives `Mondays at 08:00` and `0 18 * * 0` gives `Sundays at 18:00`): `15 22 * * *` gives `Every day at 22:15`; `0 11 * * 1-5` gives `Weekdays at 11:00`; `0 9,18 * * 1-5` gives `Weekdays at 09:00 and 18:00`; `0 10 * * 6,0` gives `Weekends at 10:00`; `17 13 * * 5` gives `Fridays at 13:17`; `30 21 * * 2,4` gives `Tuesdays and Thursdays at 21:30`; `5 9 1 * *` gives `Monthly on day 1 at 09:05`; `0 9 * * 7` gives `Sundays at 09:00`; `*/15 * * * *` gives `cron */15 * * * *`; `bad` gives `cron bad`. Inferred (not in tests): `0 9 * * 5,1` gives `Fridays and Mondays at 09:00`; `0 9 * 6 *` gives `cron 0 9 * 6 *`.

### 4.10 Events emitted to the frontend

Names are exact strings. The frontend registers handlers for `chat`, `alerts` and `settings` (`app.js:966, 1146, 1171`). It has no handler for `agents`; the tray consumes that event in Go (`cmd/pibot/main.go:175`).

| Event | Emitted by | Payload | When |
|---|---|---|---|
| `chat` | `Send` goroutine | `ChatUpdate`: `{messageId, event, html?, error?, done}`. `event` is a `chat.Event`: `{kind, taskId?, contextId?, partId?, text?, author?, append?, tool?}`. | Per stream item, see below. |
| `agents` | `MoveAgent`, `SetAvatar` | none (null) | After a successful relabel or avatar change. |
| `settings` | `SaveSettings` | none (null) | After a successful save and switch. |
| `alerts` | `MarkRead` | integer: unread alert count | After marking. |

`alert`, `open-view`, `open-agent`, `open-session` and `open-settings` are emitted or handled in `cmd/pibot` (spec 006). `alert` carries a `watch.Alert` and is emitted from the watcher callback in `main`, not by this package.

`chat` ordering for one message id:

- Events come from one goroutine, in stream order, so they are ordered.
- Zero or more non-terminal events (`task`, `status`, `tool`, `delta`) with `done: false`.
- Before a terminal event, zero or more extra `delta` flushes (section 4.3), one per part still showing a held-back prefix, in no defined order.
- Exactly one event with `done: true` ends the turn: the terminal event or an error event. The error event has `event` as its zero value (`kind` empty). One exception: a stream that ends silently emits no final event.
- Events for different message ids can interleave. `emit` may be called concurrently from several turns.
- The `delta` event carries the rendered HTML of the whole part text, not the delta. Its `event.text` is the raw chunk.

## 5. Boundary with `cmd/pibot` (spec 006)

- `main` builds the `kagent.Client`, the watcher and the `emit` function (`app.Event.Emit`, which drops events until the app exists), then calls `desktop.New` and `ConfigureSettings`, and registers the service with Wails.
- The tray and windows listen for `desktop.AgentsEvent` and `desktop.SettingsEvent` to refresh the agent menu.
- Wails binds every exported method of `Service`. The frontend calls them by name.
- Notifications and the `alert` event come from the watcher callback in `main`.
- The agent computer's screen is a split pane in the main window ([103](../103-agent-computer-split-view/design.md)); the tray item and the `open-agent-computer` event call `showComputer` in `cmd/pibot`, which uses `AgentComputerLink` only to check that a token is saved (falling back to the Settings window) and then emits `show-agent-computer`. The separate "Agent computer" window is now only the pop-out (`popout-agent-computer`), which opens the viewer link `AgentComputerLink` returns ([007](../007-agent-computer/design.md)).

## 6. Failure modes

| Failure | Behavior |
|---|---|
| kagent unreachable | `Status` reports `error` and empty `user`. Other methods return the client error, which the frontend sees as a rejected call. `Agents`, `Sessions`, `Schedules`, `Executions` still return `[]` alongside the error. |
| Timeout (30 s, 1 min, 15 s) | The client call fails with the context error text. No retry. |
| Stream error mid-reply | One `chat` event with the error and `done: true`. Held-back text is not flushed. |
| User stop | The error event reads `Stopped.`. |
| 30 minute turn limit | The error event carries the context error text, not `Stopped.`. |
| `Stop` with no task id yet | Local cancel only. The server task may continue (inferred). |
| `CreateSession` fails on a new chat | `Send` returns the error. No event is emitted. |
| Per-schedule `Executions` failure in `AgentPanel` | Ignored. Runs for that schedule are missing and nothing reports it. |
| `History` failure in `Library` or naming | The chat is skipped or left unnamed, silently. |
| Settings file unreadable or invalid | `main` logs and falls back to the default URL. `SaveSettings` returns the load or write error and changes nothing, so an invalid file must be fixed by hand before the endpoint can be saved. `Settings` ignores the error and shows the default agent computer URL and no token. |
| Settings path unavailable (`ConfigureSettings` never called) | `Settings` returns `kagentUrl` but empty `source`, `default` and `path`. `SaveSettings` returns `settings are not available` (it tests `Path == ""`). `TestEndpoint` returns a `Status` with the normalized URL and the error `settings are not available` (it tests `Dial == nil`; it never rejects). |
| Stream ends without a terminal event | No final event. The UI is not told the turn ended (inferred, untested). |

## 7. Security and privacy

- The settings file holds the kagent URL, the agent computer URL and the agent computer token (mode 0600, directory 0700; the token is stored as plain text, see [007](../007-agent-computer/design.md)). It never holds the kagent token; `KAGENT_TOKEN` is read from the environment in `main` and sent only to the startup endpoint's host and the default host, also after `SaveSettings` switches to another URL (`kagent.NewScoped`, `TestScopedTokenFollowsSetURL`). `Settings` and the `settings` event never carry the agent computer token (`TestAgentComputerSettings`). `AgentComputerLink` puts it in the link's `#token=` fragment, but it is a package function `desktop.AgentComputerLink(svc)`, not a Service method, so Wails doesn't bind it and the webview can't call it (2026-11-15): Go opens the pop-out window and, on the `browser-agent-computer` event, the system browser itself. The screen pane does not need it: `AgentComputerTicket` posts with the token inside Go and hands the webview only a single-use ticket and the `wss` URL, so the token itself never leaves Go on that path ([103](../103-agent-computer-split-view/design.md)).
- `NormalizeURL` rejects embedded credentials, query strings and fragments, so a token pasted into the URL is refused.
- `Log(message)` writes whatever the frontend sends to the app log, prefixed `ui: `. The service does not filter it, so the frontend must not send message content (inferred rule; spec 006).
- Agent text is rendered as Markdown with raw HTML omitted, so a reply cannot inject markup into the webview ([D3](../../docs/DESIGN.md), AGENTS.md section 3). `href` and image URLs from Markdown are still rendered; goldmark's default URL filtering applies.
- The service sends chat text to the kagent controller over the tailnet only. It stores no transcript. The derived-title cache keeps the first 20 runes of a user's first message in memory until the app exits.
- Library regexes read message text but only return links and file paths. Nothing is written or fetched by the service.
- Identity is whatever the controller assigns (`insecure` mode, one shared user).
- Tests use invented text only. No backup or transcript content belongs in this spec or its tests.

## 8. Test plan

Existing tests (stdlib `testing`, fakes, no cluster, no Wails):

`internal/desktop/desktop_test.go`
- `TestSendCreatesSessionAndStreamsRenderedUpdates`: empty session id creates a session, events are rendered and end with `done`.
- `TestSendRejectsEmpty`: empty text is refused.
- `TestStabilizeHoldsBackMarkerOnlyLine`: eight input and output pairs.
- `TestPartStreamSkipsDuplicatesAndFinishesExact`: duplicate snapshots skipped, exact finish, second finish empty.
- `TestSessionsNeverNil`: nil list becomes `[]`.
- `TestMarkdownMarksMermaidBlocks`: `language-mermaid` class contract and escaping inside code.
- `TestSessionsTitleUnnamedChats`: derived title, named chat kept, History called once across two calls (cache).
- `TestSaveSettingsSwitchesEndpoint`: test does not switch, bad URL fails, save writes the file and switches the fake, event is `settings`, reset clears `kagentUrl` in the file.
- `TestAgentComputerSettings`: link fails before a token is saved; `SaveAgentComputer` strips `Bearer `, reports `agentComputerTokenSet` and the default URL; an empty token keeps the saved one; `SaveSettings` keeps the agent computer values; the JSON of `Settings()` does not contain the token. Detail in [007](../007-agent-computer/design.md).

`internal/desktop/panel_test.go`
- `TestAgentPanel`: filter by agent, upcoming order and phrase, runs order and failure field.
- `TestSessionComputer`: `READY` and `SUSPENDED` pass through.
- `TestLibraryCollectsLinksAndFiles`: link, file and media extraction, and that two calls of one screenshot tool give two media items with `image` data URLs.

`internal/desktop/replay_test.go`
- `TestReplaySnapshots`: skipped unless `PIBOT_REPLAY_OUT` is set; writes raw and stabilized HTML sequences for the RCA harness.

`internal/settings/settings_test.go`
- `TestSaveLoadRoundTrip`, `TestNormalizeURL` (three accepted, seven rejected inputs).

`internal/cronphrase/cronphrase_test.go`
- `TestDescribe`: the twelve cases in section 4.9.

Gaps (no test today):

- `Stop`: task id known, task id unknown, `Cancel` error.
- The `Stopped.` error path, the stream error path, and a stream that ends without a terminal event.
- Terminal flush order in `Send` (extra `delta` before the terminal event).
- Event `agents` from `MoveAgent`; `alerts` from `MarkRead`.
- `Alerts` returning `[]`; `History` result shape; `Status` on error.
- `AgentPanel` with a failing `Executions`; the 10 per schedule and 20 total limits; paused sorting by next run.
- `Library` limits (15 chats, 4 concurrent, 30 screenshots), duplicate removal, write-tool argument parsing, trailing punctuation trimming, path pattern edges.
- `nameSessions` when `History` fails or has no user text.
- `SaveSettings` with a path of `""`, with a load or save error (invalid JSON in the file), with an API that has no `SetURL`; `TestEndpoint` without `Dial`.
- Raw HTML omission in `Markdown` (no test pins it).
- `Save` file mode and the 0700 directory; invalid JSON in `Load`.
- cronphrase: lists in non-sorted order, `MON-FRI`, `SAT,SUN`, three-time lists, rejected `dom` and `dow` together.

What proves it works: `go build ./... && go vet ./... && go test ./...` (AGENTS.md section 7), plus the flicker replay in the RCA. A cluster smoke test is `bin/pibot-probe -ask <agent> -trace` for the stream, and running the signed `.app` for the full path. This spec adds no new test requirement.

## 9. Rollout and rollback

This spec adds no code. For the code it describes:

- Rollout: part of the `pi-bot` binary. `make app`, `make windows`, `make linux` build it. No cluster change, no CRD, no schedule change.
- Rollback: install the previous build. The only persistent state is `settings.json`. A newer build can also write the two agent computer keys; an older build ignores unknown keys on load but drops them on its next save, so a file written by either loads in both and the older build loses the agent computer URL and token when it saves. Deleting the file restores the default endpoint.
- `MoveAgent`, `SetPaused` and `RunNow` change live cluster state (labels, schedule pause flag, a new execution). They are user actions in the app, not rollout steps. Their reversal is to call them again.

## 10. Open questions

Code and docs that disagree (the code is documented above):

1. Comment says HTML is escaped, behavior is omission. `internal/desktop/desktop.go:205` reads "Raw HTML in the source is escaped." The goldmark default renders a `<!-- raw HTML omitted -->` comment, and docs say "omitted" (AGENTS.md section 3 line 46, `docs/DESIGN.md:54`) or "removed" (`docs/ARCHITECTURE.md:48`, `:298`). No test pins this. The code comment should be fixed or a test added.
2. Computer state words. AGENTS.md section 8 says the panel shows "Awake, Asleep or Starting". The Go side returns `READY`, `SUSPENDED`, `CREATING` and others (`internal/desktop/panel.go:105`, `internal/kagent/kagent.go:197-204`). The mapping to words lives in the frontend (`cmd/pibot/frontend/app.js:399`, unchanged). Not a contradiction, but the Go contract is the upper-case state.
3. `AGENTS.md` section 8 says Library collects `/data/...` paths. The path pattern also accepts `/workspace/`, `/home/` and `/tmp/` (`internal/desktop/panel.go:199`). `docs/DESIGN.md:172` says the Library is loaded only when the tab opens; the frontend matches: it calls `Library` only when the tab is clicked or is already open when the agent changes (`cmd/pibot/frontend/app.js:415`, `app.js:444`).
4. `docs/ARCHITECTURE.md:99` says Go holds back "a line that is still only a Markdown marker". The code does this only for the last line of a part, only for live updates, and a lone marker with no earlier newline renders as an empty string (`stabilize("-")` returns `""`, `internal/desktop/stream.go:24-31`). The docs do not mention this case.
5. Endpoint normalization. AGENTS.md section 8 and `docs/ARCHITECTURE.md:64` describe one precedence order without saying that flag and environment values are not normalized (`cmd/pibot/main.go:352-368`, the `endpoint()` function), while saved values are (`internal/desktop/settings.go:146`).
6. `Settings` strings. `SettingsConfig.Source` comment (`internal/desktop/settings.go:26`) lists `flag, env, settings or default`, which matches `main`. `SaveSettings` can set `settings` or `default` only. After saving with `""` while a flag was in use, the source reads `default` although the flag still wins at next launch.

Behavior without a decision recorded anywhere (not disagreements):

- A stream that ends without a terminal or error item sends no final `chat` event. Should the service synthesize one?
- A `Stop` before the `task` event cancels only locally. Should it wait for the task id?
- 30 minute turn timeout reports the raw context error, not a friendly message.
- `Send` accepts whitespace-only text.
- `nameSessions` caches an empty title for a session with no user text, so it is never retried.
- `AgentPanel` hides per-schedule `Executions` errors.
- The extra `delta` flushes before a terminal event come out in map order, so with several parts their order varies between runs (`internal/desktop/stream.go:61`, `internal/desktop/desktop.go:284`). The final HTML per part is still exact.
- `ConfigureSettings` is exported and so bound to the webview; the frontend could call it. Whether that is intended belongs to spec 006.
- `Log` accepts any string from the frontend. No size limit or rate limit.
- `Library` sends up to 30 screenshots as inline data URLs in one call, each up to 8 Mi base64 characters (spec 003), with no total byte cap (`internal/desktop/panel.go:135, 184-192`).
- `SaveSettings` now fails when the settings file cannot be parsed, instead of writing over it (`internal/desktop/settings.go:152-155`). Whether that is wanted is not recorded anywhere.
- `Settings()` ignores a load error and so shows the default agent computer URL for a broken file (`internal/desktop/settings.go:55`).
