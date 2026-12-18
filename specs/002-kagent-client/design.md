# 002 kagent client: gRPC-Web transport, typed API, probe

Status: Implemented
Updated: 2026-11-15
Covers: [`internal/grpcweb/`](../../internal/grpcweb/), [`internal/kagent/`](../../internal/kagent/), [`cmd/pibot-probe/`](../../cmd/pibot-probe/)

This is an as-built spec. It describes what the code does on 2026-11-14 against kagent `v1.0.0-alpha17`, not what it should do. It contains no backup or transcript content.

Extended by [102](../102-adk-agent-avatars/design.md): `Agent.Avatar` and `Agent.Mascot` (resolved for icon `adk`), and `SetAvatar`, which writes the `pi-bot/avatar` label on owned Agents only.

## 1. Context and problem

The kagent controller on the `k3s` box is reachable from a laptop only through the Tailscale Service in front of the kagent UI nginx. That nginx forwards gRPC-Web under `/api/<pkg>.<Service>/<Method>` and answers native gRPC with a 502 (AGENTS.md §4.1). Every pi-bot program (desktop app, `pibot-sync`, `pibot-probe`) therefore needs a gRPC-Web client plus a typed layer over the kagent protos. Rationale for the hand-written transport: [docs/DESIGN.md D1](../../docs/DESIGN.md). Rationale for the switchable endpoint: [D11](../../docs/DESIGN.md).

Three pieces:

- `internal/grpcweb`: framing over `net/http`, protobuf bodies, no other dependency than `google.golang.org/protobuf`.
- `internal/kagent`: `Client`, domain types, and one method per kagent RPC the repo uses.
- `cmd/pibot-probe`: a read-only diagnostic CLI built on `kagent.Client`.

## 2. Goals and non-goals

Goals:

- Call kagent unary and server-streaming RPCs over gRPC-Web with generated protos for bodies.
- Present agents, sessions, schedules, executions and chat as plain Go values with JSON tags (the desktop app serialises them to the webview).
- Let the endpoint change while the client is shared by several goroutines.
- Offer a terminal check that the API is reachable and that one agent answers.

Non-goals (as built):

- No native gRPC, no HTTP/2-specific features, no client streaming, no bidirectional streaming.
- No message compression, no retries, no backoff, no keepalive, no connection health tracking.
- No TLS configuration beyond Go defaults, no auth flow. A bearer token can be passed in, nothing obtains one.
- No sleep/wake of sessions (`SuspendSession`/`ResumeSession` are not called).
- No delete of agents, templates or schedules (the client has no such methods).

## 3. User-visible behaviour: `pibot-probe`

Source: [`cmd/pibot-probe/main.go`](../../cmd/pibot-probe/main.go). It is the only user-facing surface in this spec. It prints to stdout and takes no stdin.

### 3.1 Flags

| Flag | Default | Meaning |
|---|---|---|
| `-url` | `kagent.DefaultURL` = `http://kagent-api.localhost:8080` | kagent UI origin; the client appends `/api` |
| `-ask` | empty | Agent name. When set, run the smoke test instead of the survey. The namespace is hard-coded to `kagent`. |
| `-text` | `Reply with one short sentence: who are you?` | Message sent by `-ask` |
| `-trace` | false | With `-ask`, print one line per stream event |

The whole run has a 5 minute deadline (a `context.WithTimeout` on the background context). The client is created with an empty token. The tool reads no environment variable (`PIBOT_KAGENT_URL` and `KAGENT_TOKEN` are not consulted). There is no `-namespace` flag.

### 3.2 Survey mode (no `-ask`)

Output, in order, one call after another:

1. `user: <sub>` from `GetCurrentUser`. If this call fails the tool exits (see exit codes).
2. One line per agent, in `Agents()` order (pinned first, then display name, case-insensitive): `agent %-16s ready=%-5v harness=%-14s %s` with agent name, `Ready`, harness name, description.
3. One block per schedule, in `Schedules()` order (agent name, then schedule name). Header: `schedule "<name>" agent=<agent> cron="<cron>" tz=<zone> paused=<bool> next=<local time, 2006-01-02 15:04:05> runs=<n> err=<err|nil>`, where `n` is the number of executions returned by `Executions(id, 3)`. An executions error is printed in `err=` and does not stop the run. Each execution follows as `  run <created local time> <STATE> session=<id>`.
4. If at least one agent exists, take the first agent in list order: `sessions for <name>: <n> err=<err|nil>`. If it has sessions, take the newest and print `history of <id>: <n> messages err=<err|nil>`. Errors here are printed, not fatal.

A zero `NextRun` prints in local time as the zero date; the tool does not special-case it.

### 3.3 Smoke mode (`-ask <agent>`)

1. Generate an id `probe-<unix nanoseconds>`. The same id is used as the session request id and as the message id.
2. `CreateSession(agent, id, chat.Title(text))`. This creates a real session on the cluster (the only write the tool makes). Print `session: <id>`.
3. `Send(...)` and consume the stream. The first stream error ends the run through `log.Fatal` before any `reply:` line is printed, even if deltas were already accumulated.
   - With `-trace`, each event prints `<elapsed rounded to ms, width 7> <kind, width 14> part=<id> append=<bool> len=<len(text)> author="<author>"`.
   - Events of kind `delta` accumulate into a map keyed by part id: `append` adds text, otherwise it replaces the part text.
   - `chat.Title(text)` is the session name: whitespace collapsed, cut to 20 runes plus `...` when longer.
   - Events of kind `status`, `failed`, `input-required` print `[<kind>] <text>` immediately.
4. After the stream ends, print `reply: <text>` once per accumulated part (map iteration order, so order between parts is not guaranteed), then `took: <elapsed rounded to ms>`.

### 3.4 Exit codes

- `0`: the run reached its end, including when individual survey lines print an `err=`.
- `1` (via `log.Fatal`, which also prints the error with a timestamp to stderr): `GetCurrentUser`, `Agents`, `Schedules` failed (survey); `CreateSession` failed, or any stream error (smoke). A `failed` stream event is printed but does not by itself change the exit code; a transport error, a decode error, the 5 minute deadline, or `kagent: chat ended without a final task state` (stream ended with no `completed`, `failed` or `input-required` event) does.
- Flag errors exit with the `flag` package's code `2`.

## 4. Design

### 4.1 gRPC-Web wire format as implemented (`internal/grpcweb`)

Types:

- `Client{BaseURL string; HTTP *http.Client; Token string}`. `BaseURL` includes the `/api` prefix (e.g. `https://host/api`). `HTTP` nil means `http.DefaultClient`. `Token` non-empty adds a bearer header.
- `Status{Code int; Message string}` implements `error` as `grpc status <code>: <message>`. Non-OK gRPC outcomes are always returned as `*Status`, so callers use `errors.As`.

Request (both unary and streaming):

- `POST` to `url.JoinPath(BaseURL, method)` where `method` is `pkg.Service/Method`. A join error is returned as is.
- Body is exactly one frame: 1 flag byte `0x00`, 4 byte big-endian length, the marshalled protobuf. No compression is ever requested or sent.
- Headers: `Content-Type: application/grpc-web+proto`, `Accept: application/grpc-web+proto`, `X-Grpc-Web: 1`, and `Authorization: Bearer <Token>` only when `Token` is non-empty. No `grpc-timeout`, no `X-User-Agent`.
- The request context governs the HTTP call and the body read. The transport sets no timeout of its own.

Response handling, in order:

1. Transport error from `Do` is returned unwrapped.
2. HTTP status other than 200: error `grpcweb: <method>: HTTP <code>: <first 512 bytes of body, trimmed>`. This is a plain error, not a `*Status` (so a 502 from nginx is distinguishable from a gRPC status).
3. Trailers-only reply: if the HTTP headers carry `Grpc-Status` other than empty or `0`, the body is closed and a `*Status` is returned, with `Grpc-Message` as message.
4. Otherwise the body is read as a frame sequence (below).

Frame reading:

- Each frame: 5 byte header then payload. Clean EOF before a header ends the sequence successfully (a reply with no trailer frame is accepted as success).
- A short read inside a header or payload yields `grpcweb: read frame: <err>` (this includes context cancellation surfacing as a read error).
- Length above `maxFrameSize` = 64 MiB (`64 << 20`) yields `grpcweb: frame of <n> bytes exceeds limit` before any allocation. Each payload is allocated per frame.
- If the flag byte has bit `0x80` set, the frame is a trailer block and ends the sequence. Its payload is parsed as HTTP/1 header lines (MIME header format, so keys are case-insensitive). `grpc-status` empty or `0` is success; a non-numeric value yields `grpcweb: bad grpc-status "<v>"`; otherwise a `*Status`. The `grpc-status` and `grpc-message` of a trailers-only reply (HTTP headers) go through the same decoding, so a non-numeric header value is also a plain `grpcweb: bad grpc-status` error. A trailer parse failure (other than EOF) yields `grpcweb: parse trailers: <err>`.
- All other flag values (including `0x01`, compressed) are treated as uncompressed messages. Compression is not detected or rejected.

Status message decoding: `grpc-message` is percent-decoded with `url.PathUnescape`; if decoding fails the raw string is used.

Unary (`Client.Unary(ctx, method, in, out) error`):

- Exactly one message frame is required. Zero messages: `grpcweb: <method> returned no message`. A second message: `grpcweb: <method> returned more than one message`. Protobuf decode failure: `grpcweb: decode <method>: <err>`.
- A trailer error after the message is returned even though `out` was filled. The response body is always closed.

Server streaming (`Stream[T proto.Message](ctx, c, method, in, newOut func() T) iter.Seq2[T, error]`):

- A package function (generic), not a method. Returns a Go 1.23 range-over-func iterator. The request is sent when iteration starts, not when `Stream` is called.
- Each message frame becomes one decoded `T` from `newOut()`. At most one error is yielded, then the sequence ends (request error, frame error, decode error `grpcweb: decode <method>: <err>`, or trailer status). A non-OK trailer after N messages yields N values and then one error.
- Breaking out of the loop stops reading and closes the body. Zero messages is not an error for streams.

Not implemented: gRPC-Web text mode (`application/grpc-web-text`), `grpc-encoding`, response header or trailer exposure to callers, request metadata other than the bearer token.

### 4.2 `kagent.Client`

Construction and endpoint switching:

- `New(baseURL, token string) *Client`. `token` is fixed at construction and reused by every later `SetURL`.
- `SetURL(baseURL)` builds a new transport with `BaseURL = TrimRight(baseURL, "/") + "/api"`, an `http.Client` with `Timeout: 0` (no overall timeout), and the stored token, and swaps it in with an atomic pointer. Calls in flight finish on the transport they started with; new calls use the new one. It is safe for concurrent use and does not validate the URL.
- `DefaultURL = "http://kagent-api.localhost:8080"`.
- Timeouts: none in the library. Every deadline is the caller's context. `pibot-probe` uses 5 minutes (section 3.1). The desktop app's choices are out of scope here.
- Paging constants: `pageLimit = 100` per request, `maxPageCount = 1000` pages.

Paging rule (all list methods except `ListHarnesses`): request pages of 100 with the previous `next_page_token`; stop when the token is empty or the call errored. A repeated token yields `kagent: repeated page token "<t>"`. More than 1000 pages yields `kagent: too many pages`. Items from a page that returned together with an error are still appended before the error is returned, but `Agents` discards them (it fails as a whole) and `History` returns `nil` plus the error.

Identity and shared types:

- `Ref{Namespace, Name}` (JSON `namespace`, `name`). `Ref.Tenant()` = `namespace/name`, the A2A tenant string. Conversion to `ResourceReference` is private.
- `Object` = `map[string]any`, a Kubernetes object as kagent's CRUD API carries it (`StructuredObject.value` converted with `AsMap`).
- `Agent` (JSON): `ref`, `displayName`, `description`, `ready`, `reason` (omitempty), `harness`, `template` (omitempty), `labels` (omitempty), `pinned`, `group`, `managed`, `subagents` (omitempty), `modelConfig`, `tools`, `instructions`, `revision` (all omitempty), `icon` (omitempty).
- `Session` (JSON): `id`, `name`, `state`, `updatedAt`. `state` is the runtime state name with the prefix `RUNTIME_STATE_` removed.
- `Schedule` (JSON): `id`, `agent` (`Ref`), `name`, `cron`, `timeZone`, `prompt`, `paused`, `timeout` (a `time.Duration`, so nanoseconds in JSON), `nextRun`. It carries a private etag taken from the server on every read; it is not serialised, so a Schedule rebuilt from JSON cannot be passed to `UpdateSchedule` with a valid etag.
- `Execution` (JSON): `id`, `scheduleId`, `sessionId`, `taskId`, `state`, `manual`, `createdAt`, `finishedAt`, `failure` (omitempty). `state` has the prefix `SCHEDULED_RUN_EXECUTION_STATE_` removed. `manual` is true when `manual_request_id` is non-empty. `finishedAt` is the zero time unless `completed_at` is set. `Execution.Done()` is true for `SUCCEEDED`, `FAILED`, `TIMED_OUT`. In the pinned protos (`scheduled_runs.pb.go`) the other states are `UNSPECIFIED`, `PENDING`, `RUNNING`, so no terminal state is missed.

Constants: `DisplayNameAnnotation = "pi-bot/display-name"`, `PinnedLabel = "pi-bot/pinned"`, `GroupLabel = "pi-bot/group"`, `PartOfLabel = "app.kubernetes.io/part-of"`, `PartOfValue = "pi-bot"`. API version used when writing: `api.kagent.dev/v1alpha3`.

### 4.3 Exported methods and the RPC each calls

Service prefixes: `kagent.api.v1.{AgentService, AgentTemplateService, SessionService, ScheduledRunService, SystemService, HarnessService}` and `lf.a2a.v1.A2AService`. All are unary except `SendStreamingMessage`.

| Method | RPC | Returns and behaviour |
|---|---|---|
| `User(ctx) (string, error)` | `SystemService/GetCurrentUser` | The `sub` string claim; empty string if the claim is absent. |
| `Agents(ctx) ([]Agent, error)` | `AgentService/ListAgents` (paged), `AgentTemplateService/ListAgentTemplates` (paged), `HarnessService/ListHarnesses` (once) | See 4.4. A failure of ListAgents or ListAgentTemplates fails the call. A failure of ListHarnesses is swallowed and leaves every `Icon` empty. |
| `Sessions(ctx, agent Ref) ([]Session, error)` | `SessionService/ListSessions` (paged, filtered by agent) | Sorted by `UpdatedAt` descending, also when an error occurred partway (partial list plus error). |
| `DeleteSession(ctx, id) error` | `SessionService/DeleteSession` | Error only. |
| `SessionState(ctx, id) (string, error)` | `SessionService/GetSession` | Runtime state name without prefix: `CREATING`, `READY`, `SUSPENDED`, `FAILED`, `DELETING`, `DELETED` (per the code comment; an unknown or unset enum prints its proto name, e.g. `UNSPECIFIED`). |
| `History(ctx, agent, sessionID) ([]chat.Message, error)` | `A2AService/ListTasks` (paged by `next_page_token`) | Request: tenant `ns/name`, `context_id` = session id, page size 100, `include_artifacts` true. The tasks are converted with `chat.History` (see spec 003 when written). |
| `CreateSession(ctx, agent, requestID, name) (string, error)` | `SessionService/CreateSession` | Returns the session id. Errors: `kagent: session creation returned no id` if the id is empty; `kagent: session failed: <failure message>` if the returned state is `FAILED`. `requestID` is passed as the idempotency key. |
| `Send(ctx, agent, sessionID, messageID, text) iter.Seq2[chat.Event, error]` | `A2AService/SendStreamingMessage` (server streaming) | See 4.5. |
| `Cancel(ctx, agent, taskID) error` | `A2AService/CancelTask` | Request: tenant, `id` = task id. The returned Task is discarded. |
| `GetAgentObject(ctx, ref) (Object, error)` | `AgentService/GetAgent` | The Agent CR as a map. gRPC status 5 (NotFound) returns `nil, nil`. |
| `GetTemplateObject(ctx, ref) (Object, error)` | `AgentTemplateService/GetAgentTemplate` | Same, for AgentTemplate. |
| `PutAgent(ctx, ref, obj, update bool) error` | `AgentService/UpdateAgent` if `update`, else `CreateAgent` | `obj` is wrapped in a `StructuredObject{api_version: api.kagent.dev/v1alpha3, kind: "Agent"}`. Fails if `obj` cannot be converted to a protobuf Struct. |
| `PutTemplate(ctx, ref, obj, update bool) error` | `AgentTemplateService/UpdateAgentTemplate` or `CreateAgentTemplate` | Same, with kind `AgentTemplate`. |
| `SetGroup(ctx, ref, group) error` | `GetAgent`, `UpdateAgent`, then `GetAgentTemplate`, `UpdateAgentTemplate` | See 4.6. |
| `Schedules(ctx) ([]Schedule, error)` | `ScheduledRunService/ListScheduledRuns` (paged) | Skips entries with `deleted_at` set. Sorted by agent name, then schedule name (agent namespace is not part of the sort key). Partial list plus error possible. |
| `CreateSchedule(ctx, s, requestID) (Schedule, error)` | `ScheduledRunService/CreateScheduledRun` | Sends agent ref, request id and config built from `s`. Returns the created schedule (zero value fields if the reply lacks one). |
| `UpdateSchedule(ctx, s) (Schedule, error)` | `ScheduledRunService/UpdateScheduledRun` | Sends `s.ID`, the etag held in `s`, and the full config. The etag comes from the `Schedule` returned by an earlier `Schedules`, `CreateSchedule`, `UpdateSchedule` or `SetPaused`; with an empty or stale etag the server decides the outcome (this code does not check). |
| `SetPaused(ctx, id, paused) (Schedule, error)` | `GetScheduledRun`, then `UpdateScheduledRun` | Read-modify-write: fetch the schedule, flip `paused`, send the whole config with the fresh etag. Not atomic beyond the etag guard. |
| `Trigger(ctx, id, requestID) (Execution, error)` | `ScheduledRunService/TriggerScheduledRun` | Returns the new execution. |
| `Executions(ctx, scheduleID, limit) ([]Execution, error)` | `ScheduledRunService/ListScheduledRunExecutions` (paged) | Stops paging once `limit > 0` and at least `limit` items are collected; sorts by `CreatedAt` descending; truncates to `limit`. `limit <= 0` means all. The sort happens after the cut-off, so with a limit the result is the newest `limit` of the pages fetched, which equals the newest overall only if the server returns newest first (assumed, not checked). A partial list plus error is possible. |

Schedule config mapping (both directions): `name`, `schedule` (cron), `time_zone`, `prompt`, `paused`, `execution_timeout` (sent only when `Timeout > 0`; read back as a duration, zero when absent). `NextRun` is set from `next_execution_time` only when present, else the zero time.

### 4.4 `Agents()` assembly

The Agent CR (map form) is read as follows. Missing or wrongly typed fields yield empty values, never errors.

- `DisplayName`: annotation `pi-bot/display-name`, else the agent name.
- `Harness`: `spec.harnessRef.name`.
- `Labels`: `metadata.labels` as strings; the field stays nil when there are none.
- `Pinned`: label `pi-bot/pinned == "true"`. `Managed`: label `app.kubernetes.io/part-of == "pi-bot"`.
- `Group`: label `pi-bot/group`, else the namespace.
- Template: `spec.template.ref.name` sets `Template` and selects the template spec from the template list by (namespace of the agent, name); a ref to a template that is not in the list gives an empty spec. With no ref, `spec.template.inline` is used.
- From the template spec: `Description` = `description`, `Instructions` = `systemPrompt` (inline text only; `systemPromptFrom` is not read), `ModelConfig` = `modelConfig.name`.
- Tools: each `tools[]` item with a `subAgent` object appends its `name` to `Subagents` (an empty string if the name is missing); each with `mcp.server.name` appends to `Tools`. An item with both appends to both.
- `Revision` = `status.latestSuccessfulRevision`.
- `Ready`: from `status.conditions` where `type == "Ready"`: true when `status == "True"`. When not ready, `Reason` = that condition's `message`. No Ready condition means `Ready=false` with an empty reason.
- `Icon`: the harness icon (4.7) for `(agent namespace, harness name)` from the `ListHarnesses` result; empty when the harness is unknown or the list failed.

Sort order of the result: pinned agents first, then `DisplayName` compared case-insensitively. The sort is not stable between equal keys.

### 4.5 `Send` stream semantics

- Request: `SendMessageRequest{tenant: ns/name, message: {message_id, context_id = sessionID, role USER, one text part}}`. The caller must create the session first; this method does not.
- Each `StreamResponse` goes through `chat.Map`, which returns zero or more `chat.Event`. They are yielded in order. Event kinds: `task`, `delta`, `status`, `completed`, `failed`, `input-required`, `tool`. `Terminal()` is true for `completed`, `failed` and `input-required`.
- If the stream ends cleanly but no yielded event reported `Terminal()` and the context is not cancelled, one error is yielded last: `kagent: chat ended without a final task state`. A transport or frame error (including `grpcweb: read frame: context canceled` when the context is cancelled mid-stream) is yielded as is and ends the iterator. The "no final state" error is suppressed only when the stream ended cleanly and the context is already done. After a `Terminal()` event nothing is forced; the stream's own end ends the iterator.
- Breaking out of the loop closes the HTTP response.

### 4.6 `SetGroup`

1. `group` must match `^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$` (DNS-1123 label, max 63). Otherwise error `group "<g>": use lowercase letters, digits and dashes (max 63)`.
2. `GetAgentObject`; nil gives `agent <ns>/<name> not found`.
3. The object must carry label `app.kubernetes.io/part-of=pi-bot`; otherwise `agent <ns>/<name>: not managed by pi-bot` and nothing is written. On success the `pi-bot/group` label is set, `metadata.managedFields` and `status` are deleted, and `metadata.resourceVersion` is kept, so a concurrent change fails the update.
4. `PutAgent(update=true)`.
5. If `spec.template.ref.name` is set: `GetTemplateObject`; nil, an unmanaged template or a Get error ends the method without touching the template (a Get error is returned, the other two return nil); otherwise relabel and `PutTemplate(update=true)`.

The two writes are not atomic: a failure on the template write leaves the Agent in the new group.

### 4.7 Harness icon matching

`HarnessIcon(runtime, image, name string) string`, pure function. Icon ids map to files under `cmd/pibot/frontend/icons/harness/`.

1. If `lower(runtime)` is exactly `kagent`, return `adk`.
2. Otherwise test three strings in order: `runtime`, the image repository path (`imageName(image)`), then `name`. Each is lower-cased. For each string, the first matching rule below wins. Match is a whole-word regexp (`\b...\b`):

   | Word | Icon |
   |---|---|
   | `claude` | `claude-code` |
   | `codex` | `codex` |
   | `opencode` | `opencode` |
   | `openclaw` | `openclaw` |
   | `hermes` | `hermes` |
   | `cursor` | `cursor` |
   | `pi` or `pigo` | `pi` |
   | `adk` | `adk` |

3. No match anywhere returns `""`.

`imageName`: cut at `@` (digest), strip a trailing `:tag` only if the colon is after the last `/`, then drop the first path segment if it contains `.` or `:` (a registry host). So `ghcr.io/dimetron/pi-go-kagent@sha256:...` becomes `dimetron/pi-go-kagent`, and the word `kagent` inside an image path does not give `adk`. `pi-go` matches `pi` because `-` is a word boundary; `pipeline` does not.

`ListHarnesses` is called with an empty request, once per `Agents()` call, and has no paging. Icons are keyed by (namespace, harness name) from each harness's ref, using its `runtime` and `workload_image` fields.

### 4.8 Callers (context only)

`cmd/pibot`, `cmd/pibot-sync` and `cmd/pibot-probe` call `kagent.New`. The app and `pibot-sync` pass `KAGENT_TOKEN` from the environment; the probe passes an empty token. `internal/desktop` depends on an interface satisfied by `*kagent.Client`, and calls `SetURL` on settings change ([D11](../../docs/DESIGN.md)).

## 5. Failure modes

| Situation | Result |
|---|---|
| Tailnet unreachable, DNS or TLS failure | The `net/http` error is returned unwrapped. No retry. |
| nginx 502 (native gRPC, controller down) | `grpcweb: <method>: HTTP 502: <up to 512 bytes of body>` |
| gRPC error before any frame (trailers-only) | `*Status` from headers |
| gRPC error after messages | Messages delivered, then `*Status` (stream), or the error alone (unary) |
| Unimplemented RPC (e.g. `SuspendSession` on this controller) | `*Status` with the server's code; not called by this code |
| Reply cut mid-frame or context cancelled | `grpcweb: read frame: <err>` |
| Oversized frame (over 64 MiB) | `grpcweb: frame of <n> bytes exceeds limit` |
| Body ends without a trailer frame | Treated as success |
| Compressed frame from the server | Decoded as if plain; will most likely fail as `grpcweb: decode ...` |
| Long chats | No client timeout; only the context stops a stream. A stalled server holds the call open until the context ends. |
| Etag mismatch on schedule update, resourceVersion mismatch on group update | Server error returned as `*Status`; the caller decides on a retry |
| Paging loops | `repeated page token` or `too many pages` |
| `Agents` with harness list failure | Success, icons blank |
| `Agents` with a missing template | Success, empty description and instructions for that agent |
| NotFound on `GetAgentObject`/`GetTemplateObject` | `nil, nil` (callers must check for nil) |
| NotFound elsewhere (e.g. `SessionState`, `SetPaused`) | `*Status` code 5 returned |

Concurrency: `Client` is safe for concurrent calls and concurrent `SetURL`. There is no request coalescing or caching.

## 6. Security and privacy

- Bearer token: sent in `Authorization` only when non-empty. `NewScoped(url, token, trusted...)` (used by the app since 2026-11-15) sends it only while the client's URL has the host of a trusted URL, and `SetURL` re-checks on every switch (`TestScopedTokenFollowsSetURL`). It lives in memory and is never logged by this code. Callers read it from `KAGENT_TOKEN` (app, `pibot-sync`). In `insecure` auth mode every caller is `admin@kagent.dev` (AGENTS.md §4.1).
- Error text can include up to 512 bytes of an HTTP error body and the server's `grpc-message`. Treat these as possibly sensitive when pasting.
- `pibot-probe` prints agent descriptions, schedule cron and state, session ids, and in smoke mode the agent reply. History is counted, not printed. Do not paste its output containing transcript content into issues or PRs (AGENTS.md §2).
- Write paths are limited to what the methods in 4.3 do. `SetGroup` refuses objects without the pi-bot `part-of` label. `PutAgent`, `PutTemplate`, `CreateSchedule`, `UpdateSchedule` do not check ownership; that rule is enforced by the caller (`internal/roster`).
- `-ask` creates a real session on the cluster that is not deleted afterwards.
- The controller port 8083 must stay inside the cluster or tailnet. The probe works against it through an SSH tunnel with `-url http://127.0.0.1:18083` (AGENTS.md §4.1); see Open questions item 4 about the path.

## 7. Test plan

Existing tests (stdlib `testing` + `httptest`, no cluster):

`internal/grpcweb/grpcweb_test.go` (each test runs against an `httptest` server that checks path `/api/pkg.Svc/Method`, content type and the bearer header):

- `TestUnaryRoundTrip`: request framing, one reply frame plus an OK trailer.
- `TestUnaryTrailerError`: status 5 in a trailer with a percent-encoded message decodes to `*Status`.
- `TestTrailersOnlyHeaderStatus`: status 16 in HTTP headers with an empty body.
- `TestHTTPError`: a 502 gives an error.
- `TestStreamYieldsEachFrame`: three flushed frames yield three values.
- `TestStreamTrailerErrorAfterMessages`: one message, then status 13, yields 1 value and a `*Status`.

`internal/kagent/`:

- `TestRelabelOnlyOwnedAndStripsServerFields` (agent_test.go): owned object relabelled, `resourceVersion` kept, `managedFields` and `status` removed; foreign and unlabelled objects refused.
- `TestGroupName`: valid and invalid DNS-1123 group names.
- `TestHarnessIcon` (harness_test.go): runtime beats name, BYO image matching, `kagent` runtime gives `adk`, whole-word `pi`, `kagent` inside an image path is not ADK.

Gaps (no test today):

- `grpcweb`: oversized frame, short read mid-frame, second message in unary, no message in unary, missing trailer, bad `grpc-status`, stream early break closing the body, bearer header omitted when `Token` is empty, nil `HTTP` client.
- `kagent`: `parseAgent` (labels, group fallback, template ref vs inline, tools, Ready condition), `Agents` sorting and harness-list failure tolerance, `paginate` loop and cap, `Executions` limit and sort, `Schedules` skipping deleted, `SetPaused` read-modify-write, `Schedule` config mapping, `CreateSession` failure paths, `Send` terminal-state error and cancellation, `SetGroup` end to end, `imageName` directly, `SetURL` swapping mid-flight.
- `pibot-probe`: no tests; output format and exit codes are unverified by automation.

What proves it works on the live cluster: `bin/pibot-probe -url <endpoint>` prints `user:` and a non-empty agent list; `bin/pibot-probe -ask <agent> -trace` prints a `reply:` line and ends with `took:`.

## 8. Rollout and rollback

Nothing deploys to the cluster. The code ships inside the app and the two CLIs. Rollback is a code revert. The probe is read-only except for the session `-ask` creates, which can be removed from the app's chat list or with `DeleteSession`. No cluster state needs undoing for this component. Bumping the kagent Go module pin (AGENTS.md §3) requires re-checking the method and field names in 4.3 against the new protos and bumping together with the cluster.

## 9. Open questions

1. `docs/ARCHITECTURE.md:302` says `KAGENT_TOKEN` is read from the environment. True for `cmd/pibot/main.go:57` and `cmd/pibot-sync/main.go:41`, but `cmd/pibot-probe/main.go:23` passes an empty token and reads no environment. A token-protected controller cannot be probed. Decide whether the probe should read `KAGENT_TOKEN` (needs an approved change).
2. `docs/ARCHITECTURE.md:224-227` lists `GetAgent`, `UpdateAgent`, `GetAgentTemplate`, `UpdateAgentTemplate` and the schedule methods used by the app, and omits `CreateAgent`, `CreateAgentTemplate`, `CreateScheduledRun` that `kagent.Client` calls for `pibot-sync` (`agent.go` `PutAgent`/`PutTemplate`, `schedule.go` `CreateSchedule`). The table is accurate for the app only.
3. `docs/DESIGN.md:165` describes the panel's "asleep/awake" state (and `docs/ARCHITECTURE.md:226` the panel's Computer state), while `SessionState` returns the runtime state names `CREATING`, `READY`, `SUSPENDED`, ... (`kagent.go` doc comment). The mapping to Awake/Asleep/Starting is in `internal/desktop`, outside this spec.
4. `AGENTS.md` §4.1 says the controller also speaks gRPC-Web directly on 8083 and gives `-url http://127.0.0.1:18083` for tunnels. The client always appends `/api` to the base URL (`kagent.go` `SetURL`), so with that URL it requests `http://127.0.0.1:18083/api/<Service>/<Method>`. Whether the controller serves that path was not verified here and cannot be from code. Confirm the path layout on 8083.
5. `pibot-probe` hard-codes namespace `kagent` for `-ask` and has no env fallback for `-url` (`PIBOT_KAGENT_URL` applies only to the app, `cmd/pibot/main.go:320`). AGENTS.md §3 says CLIs use `flag`; no document states the namespace limit.
6. `Schedule` carries its etag in an unexported field, so a `Schedule` that went through JSON (webview round trip) has no etag. `SetPaused` avoids this by re-reading; `UpdateSchedule` on a deserialised value sends an empty etag. Whether the server rejects an empty etag was not verified.
