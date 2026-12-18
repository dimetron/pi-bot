# 003 Chat mapping: A2A to transcript messages and stream events

Status: Implemented
Updated: 2026-11-14
Covers: [`internal/chat`](../../internal/chat/), and, as the consumer contract only, the producer [`internal/kagent` (`History`, `Send`)](../../internal/kagent/kagent.go) and the consumer [`internal/desktop/stream.go`](../../internal/desktop/stream.go)

This is an as-built spec. It describes what the code does on 2026-11-14, including behaviour that looks accidental. Anything that disagrees with the docs is listed under Open questions.

## 1. Context and problem

kagent serves chats over A2A (protobuf, `lf.a2a.v1`, from `github.com/a2aproject/a2a-go/v2/a2apb/v1`). A reply is not a flat string. It arrives as a stream of task, artifact-update, status-update and message payloads. The same content shows up several times: as incremental appends, as a full snapshot, and again inside the final Task, both as history and as artifacts. Tool calls and their results travel as data parts inside artifacts. Stored sessions return Tasks with the same duplication.

`internal/chat` turns this traffic into two shapes the UI can render without knowing A2A:

- `Message` lists, for a stored session (history).
- `Event` values, for a live reply (stream).

It is a port of kagent-mobile's `A2AMapper` and history assembly (`LiveKagentService.swift`), so the Mac app and the iOS app show the same conversation. See [DESIGN.md D4](../../docs/DESIGN.md) and [D10](../../docs/DESIGN.md).

The package is pure: no I/O, no goroutines, no state. Every function maps its arguments to a result.

## 2. Goals and non-goals

Goals:

- Map a stream payload to zero or more events (`Map`).
- Flatten a session's tasks into an ordered, de-duplicated transcript (`History`).
- Show tool calls as one entry per call, with the result attached when it arrived.
- Carry the workflow node name (author) of each message.
- Name a chat from its first message (`Title`).
- Carry the images a tool returned (for example screenshots from the agent computer) on the tool entry, base64-encoded.
- Bound what is sent to the UI (tool result size, summary length, image count and size).

Non-goals:

- Markdown rendering, HTML, and live-update smoothing. Those live in `internal/desktop` (see section 4.7).
- Network calls, pagination, sessions. Those live in `internal/kagent`.
- Sending file bytes to the UI, or rendering files. Tool-result images are the one exception: their base64 data is sent (4.4).
- Validating A2A traffic. Malformed input yields empty or partial output, never an error.

## 3. User-visible behaviour

What the user sees as a consequence of this package:

- **Replies are labelled by author.** When a message or artifact carries the metadata key `kagent.dev/a2a/author`, the bubble shows that name (for a multi-agent workflow, the node that spoke). Without it, no label. Surrounding spaces are trimmed.
- **One card per tool call.** A call and its result are one entry. It first shows as running, then done or error. Arguments and result are available on expand. A one-line summary labels the card.
- **Internal ADK plumbing is invisible.** Calls and results for `adk_request_confirmation`, `adk_request_credential` and `ask_user` never appear.
- **No duplicate replies.** A final answer that arrives as both a history message and an artifact appears once. In stored sessions an artifact whose text equals an agent history message of the same task is dropped (files on it are kept).
- **Order follows time.** A session's tasks are shown in order of their status timestamp, not the order the server returned them.
- **User echo is not shown twice.** A user-role message arriving on the stream produces no event; the app already shows what the user typed.
- **Failure and cancel are shown as a failed turn** with a message. Input-required ends the turn and carries the agent's question text.
- **Files appear on stored messages** (name, URL or media type, size). Files are not shown on live replies (section 4.5).
- **Chat names.** A new chat is named from its first message: whitespace collapsed, first 20 characters, then `...` when longer. This matches kagent's UI (`deriveSessionTitle`).
- **Long tool output is cut** at 64 KiB with a trailing note.
- **Tool screenshots.** A tool card can carry up to 4 images from its result (Anthropic image blocks from the Claude Code harness, or MCP image content from other harnesses). The image bytes are removed from the result text, so the text shows only the remaining text items.
- **MCP-style tool names are split.** A tool named `mcp__<server>__<tool>` shows as tool `<tool>` with server `<server>`.

## 4. Design

### 4.1 Input types

All from `a2apb` (`lf.a2a.v1`), read through nil-safe getters. A nil or empty value behaves as empty.

- `StreamResponse` with one payload: `Task`, `ArtifactUpdate` (a `TaskArtifactUpdateEvent`), `StatusUpdate` (a `TaskStatusUpdateEvent`), `Message`.
- `Task`: `id`, `context_id`, `status` (`state`, `timestamp`, `message`), `history` (messages), `artifacts`.
- `Message`: `message_id`, `role` (`ROLE_USER`, `ROLE_AGENT`, or unspecified), `parts`, `metadata`.
- `Artifact`: `artifact_id`, `parts`, `metadata`.
- `Part`: content is one of text, URL, raw bytes, or data (a protobuf `Value`); plus `filename`, `media_type`, `metadata`.

Two metadata keys are read:

| Key | On | Meaning |
|---|---|---|
| `kagent.dev/a2a/author` (exported as `AuthorKey`) | message, artifact | workflow node name; string value, trimmed |
| `kagent.dev/a2a/part-type` | part | `function_call` or `function_response` marks a tool part; any other value, or none, means an ordinary part |

A tool part carries its payload in the data content, a struct with these fields: `id` (call id), `name` (tool name), `args` (for a call), `response` (for a response).

### 4.2 Output types

`Message` (JSON tags in brackets):

| Field | Type | Meaning |
|---|---|---|
| `ID` [`id`] | string | stable id, see 4.4 |
| `Role` [`role`] | `user`, `agent` or `tool` | |
| `Text` [`text`] | string | empty for tool entries |
| `Author` [`author`, omitted if empty] | string | |
| `Time` [`time`] | time | the owning task's status timestamp (a nil timestamp gives the Unix epoch) |
| `Tool` [`tool`, omitted if nil] | `*Tool` | set only when `Role` is `tool` |
| `Files` [`files`, omitted if empty] | `[]File` | |

`File`: `name`, `url` (omitted if empty), `mediaType` (omitted if empty), `size` (omitted if 0).

`Tool`: `callId`, `name`, `server` (omitted if empty), `summary` (omitted if empty), `args` (omitted if empty), `result` (omitted if empty), `done`, `isError` (omitted if false), `images` (omitted if empty).

`Image`: `mediaType`, `data` (base64 text, as received). Limits: at most 4 images per result (`maxToolImages`), each at most 8 Mi base64 characters (`maxToolImageSize`); an image over the size, with empty data, or past the fourth is dropped silently.

`Event`: `kind`, `taskId`, `contextId`, `partId`, `text`, `author`, `append`, `tool`; all but `kind` omitted when empty. `Event.Terminal()` is true for `completed`, `failed` and `input-required`.

Event kinds and when they occur:

| Kind | Fields used | Meaning |
|---|---|---|
| `task` | `taskId`, `contextId` | the Task payload arrived; first event of its group |
| `delta` | `partId`, `text`, `author`, `append` | text for the bubble identified by `partId` |
| `status` | `text` | non-terminal status text (for example a working message) |
| `completed` | none | turn finished |
| `failed` | `text` | turn ended abnormally |
| `input-required` | `text` | agent wants input; ends the turn |
| `tool` | `tool` | a tool call or its result |

### 4.3 `Map`: stream payload to events

`Map` takes one `StreamResponse` and returns an ordered slice, possibly empty (nil). A nil response, or a payload kind not listed below, returns nil.

**Task payload.** Result is, in order:

1. One `task` event with the task id and context id.
2. Content events (deltas). For each artifact, in order: first the `tool` events from its parts (4.4), then, if the artifact's text (4.5) is non-empty, one `delta` with `partId` = artifact id, the text, the author from artifact metadata, and `append` false.
3. If step 2 produced nothing at all (no tool events and no deltas), fall back to history: for each history message with role agent and non-empty text, one `delta` with `partId` = message id, the text and the author from message metadata. History tool parts are never turned into tool events.
4. Status events from the task's status (4.6).

The fallback is all-or-nothing: if any artifact yields a tool event or a delta, history is ignored, even when history holds text the artifacts lack.

**ArtifactUpdate payload.** Uses the artifact in the update.

- If the artifact's parts contain any tool part (that survives the hidden-tool filter), return only the `tool` events. Any text in the same artifact is dropped.
- Otherwise, if the text is empty (including file-only artifacts), return nil.
- Otherwise return one `delta`: `partId` = artifact id, `author` from artifact metadata, `append` copied from the update's `append` flag.

The update's `last_chunk` flag is not read.

**StatusUpdate payload.** Returns the status events (4.6) for the update's status.

**Message payload.** If the role is user, or the text is empty, return nil. Otherwise return two events: a `delta` (`partId` = message id, author from message metadata, `append` false) and then `completed`. No `task` event and no ids are set on this path.

### 4.4 Tool parts

`Tools(parts)` returns one `Tool` per tool part, in part order. A part is a tool part when its `part-type` metadata is `function_call` or `function_response`. Other parts are skipped. For each tool part:

- `CallID` = data field `id`, `Name` = data field `name` (each an empty string if absent or not a string). If `Name` starts with `mcp__` and the rest contains `__` (the Claude Code harness names MCP tools `mcp__<server>__<tool>`), `Server` is the part between the two separators and `Name` is the remainder. A name with the prefix but no second separator is left whole. The hidden-tool check below runs on the split name.
- If `Name` is one of `adk_request_confirmation`, `adk_request_credential`, `ask_user`, the part is skipped. The check is by name, for calls and responses alike.
- For `function_call`: `Args` is the data field `args` as JSON, indented by two spaces, with no trailing newline, and without HTML escaping (`&`, `<`, `>` stay literal because the UI inserts text, not HTML). Absent `args` gives an empty string. `Summary` is described below. `Done` false.
- For `function_response`: `Done` true. `Result`, `IsError` and `Images` come from the data field `response` (rules below). If `Result` is longer than 65,536 bytes, it is cut at byte 65,536 and `"\n… (N more bytes)"` is appended, where N is the number of bytes cut. The cut is on a byte, so it can split a multi-byte character. `Args` and `Summary` are empty.

JSON numbers print as Go float64 values (`2.0` prints as `2`).

**Result extraction** (applied to `response`, treated as a struct; a non-struct value behaves as an empty struct):

1. `isError` = true if `isError` or `is_error` is boolean true.
2. If a field `error` exists: result is that value as text, `IsError` is true. (Text means: the string itself if it is a string, otherwise indented JSON.)
3. Else if a field `result` exists. Let the item list be `result` itself when it is a list (Anthropic blocks from the Claude Code harness), or else `result.content` when `result` is a struct holding a list (an MCP result; then `IsError` is also true if `result.isError` is true).
   - If there is an item list, go through the items in order by their `type` field:
     - `image`: an image `{mediaType, data}` is taken from `mimeType` and `data` (MCP) or, when the item has a `source` struct, from `source.media_type` and `source.data` (Anthropic). It is kept only if its data is non-empty, at most 8 Mi characters, and fewer than 4 images were kept already. Images never add text.
     - `text`: the `text` string is added to the result lines, except a text starting with `[Image: source: ` (the Claude Code harness's pointer to its own copy of an image), which is dropped.
     - any other type, or none: the item as indented JSON is added to the result lines.
     The result is the text lines joined with `"\n"`. With no text items it is empty.
   - Otherwise result is `result` as text (no images), and `IsError` is the step 1 flag, also true when `result` is a struct with `isError` true.
   The `error` field in step 2 yields no images, and step 4 yields none.
4. Else the whole `response` value as indented JSON (empty string if `response` is absent), with the step 1 flag.

**Summary** (one line labelling a call), from `args` treated as a struct:

1. `description` if non-empty.
2. Otherwise the first non-empty string among `command`, `query`, `path`, `file_path`, `url`, `pattern`, `prompt`, in that order. Non-string values count as empty.
3. All runs of whitespace (including newlines) collapse to single spaces and the ends are trimmed.
4. If longer than 100 characters (runes), keep the first 100 and append `…`.

No match gives an empty summary.

**Pairing in history.** Within `History`, tool entries come only from artifact parts of each task (not from history messages). The key is task id plus call id. The first time a key is seen, a new `Message` is appended with `ID` = `<taskId>-tool-<callId>`, role `tool`, the artifact's author, the task's time, and the tool. If the key was seen before (in the same task), no new message is added. The earlier message's `Result`, `IsError`, `Done` and `Images` are overwritten with the new tool's values, and its `Args`, `Summary`, `Name` and `Server` are kept. A tool message is placed at the position of its call, not of its result.

Consequences, as built:

- A response seen first, then a call with the same id, produces one entry whose `Done`, `Result`, `IsError` and `Images` are reset to the call's values (running, no result, no images).
- Two calls with the same id overwrite each other's result fields.
- A part without an id has call id empty, so all such parts in a task share one key.

**Live.** On the stream no pairing is done in this package. Each tool part becomes its own `tool` event, and the consumer pairs them by `Tool.CallID` (the UI moves a card from running to done or error). Per [D10](../../docs/DESIGN.md), the controller sends every call and result as its own artifact.

### 4.5 Text and files

`Text(parts)` concatenates the text content of the parts, in order, with no separator. If any part is a tool part (`function_call` or `function_response` metadata), the whole function returns an empty string, even when text parts came before it. Data, URL and raw parts add nothing. Note this check does not apply the hidden-tool filter.

`Files(parts)` returns one `File` per part that has URL or raw content:

- URL part: `name` = the part's filename, or if empty the last path element of the URL (`path.Base`, so a query string stays in the name, and an empty URL gives `.`); `url`; `mediaType`.
- Raw part: `name` = filename (may be empty), `mediaType`, `size` = byte count. The bytes and any URL are not included.
- Text and data parts are not files. No files returns a nil slice.

`Author(metadata)` returns the trimmed string at `kagent.dev/a2a/author`, or empty if metadata is nil, the key is missing or the value is not a string.

Live `Event` has no files field, so files on streamed messages are dropped. They appear once the transcript is loaded with `History`.

### 4.6 Status mapping

For a `TaskStatus`, let `msg` be the text (4.5) of the status's message (empty if none). By state:

| State | Result |
|---|---|
| `COMPLETED` | one `completed` event (message text ignored) |
| `INPUT_REQUIRED` | one `input-required` event, `text` = `msg` (may be empty) |
| `FAILED`, `REJECTED`, `CANCELED`, `AUTH_REQUIRED` | one `failed` event, `text` = `msg`; if `msg` is empty, `"Agent task ended: <STATE>"`, where `<STATE>` is the enum name without the `TASK_STATE_` prefix (for example `Agent task ended: CANCELED`) |
| any other state (submitted, working, unspecified, a nil status) | if `msg` is empty, no events; otherwise one `status` event with `text` = `msg` |

### 4.7 `History`: tasks to transcript

`History(tasks)` returns `[]Message`, in transcript order. An empty or nil input returns nil. The input slice is not modified.

1. **Order tasks** by `status.timestamp` ascending, stable (equal or missing timestamps keep input order). A missing timestamp sorts as the Unix epoch.
2. Process each task in that order. Every message produced from a task gets `Time` = that task's status timestamp. The task's set of agent reply texts starts empty.
3. **History messages**, in order. Skip a message with no text (4.5) and no files. Role is `user` if the A2A role is user, otherwise `agent` (this includes unspecified). For an agent message, record its text as a reply text of this task (also when the text is empty because the message has only files). `ID` = the message id; if empty, `<taskId>-history-<n>` where n is the number of messages in the output so far. Append the message unless its `ID` was already seen in an earlier position (in any task). The reply text is recorded even when the message itself is skipped as a duplicate id. Fields: text, author from message metadata, files. Note a history message that holds only tool parts has no text and no files, so it is skipped.
4. **Artifacts**, in order, for each:
   1. Append or update tool entries (4.4 pairing).
   2. Compute text and files. If there is no files and the text is empty or equals one of the task's agent reply texts, the artifact adds nothing more. Otherwise, if the text equals a reply text, the text is cleared and only the files are kept.
   3. `ID` = `<taskId>-<artifactId>`. Append the message (role `agent`, author from artifact metadata) unless that `ID` was already seen.
5. Text equality for de-duplication is an exact string compare. The reply-text set is per task, so an artifact never matches a history reply from a different task.

Tool entries are appended before the artifact's own text entry. If an artifact mixes tool parts and text parts, `Text` returns empty for it (4.5), so its text is lost and only the tool entries appear.

`Title(first)` returns the first message with whitespace collapsed to single spaces and trimmed; if longer than 20 characters (runes) it is cut to 20 and `...` appended. An empty input gives an empty string.

### 4.8 Stream consumer contract (not specified here)

`internal/kagent.Client.Send` runs `Map` on every response of the `SendStreamingMessage` stream, yields each event in order, and, if the stream ends without a terminal event and the context is not cancelled, yields the error `kagent: chat ended without a final task state`. A transport or stream error is yielded as is and ends the iteration. `Client.History` calls `ListTasks` with the agent's tenant, `context_id` = session id, page size 100 and `include_artifacts` true, following `next_page_token` until it is empty. It fails with `kagent: repeated page token ...` if a token repeats and with `kagent: too many pages` after 1000 pages. On any page error it returns the error and no messages; otherwise it returns `History(tasks)` of all pages combined.

`internal/desktop/stream.go` consumes `delta` events per part id. It is not part of this component, but the contract it relies on is:

- A delta with `append` true adds to that part's text. With `append` false it replaces the part's text.
- The same full text can arrive more than once (the final append-false snapshot, then the Task). The consumer drops a repeat of what the UI already shows.
- An unfinished reply is shown without a trailing line made only of Markdown markers. The marker pattern is a last line holding only characters from `- = * _ + # > | : \` ~`, or digits with an optional `.` or `)`, with optional surrounding whitespace. Such a line is held back until more text arrives. The check runs only when that last line is not blank. With no newline in the text at all, a marker-only text is held back to an empty string.
- On a terminal event the consumer re-sends the exact full text of every part whose shown text differs.
- `task` events record the task id, which `Stop` uses to cancel (`CancelTask`). Without a recorded task id, `Stop` cancels only locally.
- A `delta` whose rendered text equals what was last sent for that part is not forwarded to the UI at all. Other events are always forwarded.
- If the stream yields an error, the consumer shows the error text, or `Stopped.` when the turn was cancelled, and ends the turn.

Why this lives in desktop and not in `chat`: see the chat-flicker RCA (chat flicker, 2026-11-14) and [DESIGN.md D7](../../docs/DESIGN.md).

## 5. Failure modes

- **Malformed or partial protobuf.** No errors are returned. Missing fields read as empty. Output can be empty (nil slice).
- **Tool data not a struct.** Name and id read as empty; the part still becomes a tool entry with empty name and id, unless the name is hidden (empty is not hidden).
- **Oversized tool results.** Cut at 64 KiB (bytes). The cut may produce an invalid UTF-8 tail. Args are not capped.
- **JSON encode failure** in the indent step returns an empty string for that field.
- **Out-of-order tool parts** (response before call, duplicate ids) overwrite each other (4.4).
- **Stream ends without a terminal event.** Detected in `internal/kagent`, not here.
- **Missing message ids** in history get a synthetic id based on the output length; ids can change between loads if earlier messages are added.
- **History fallback skips text.** A task whose artifacts hold only tool parts shows the tool entries and not the history reply text (4.3).
- **Duplicate suppression is exact-match.** Whitespace or formatting differences between a history reply and an artifact show the text twice.
- **Mixed text and tool parts in one artifact** lose the text (4.3 and 4.5).
- **Oversized or surplus images** are dropped without a marker (4.2). A tool entry with only dropped images shows an empty result.

## 6. Security and privacy

- The package holds no credentials and makes no network calls. It logs nothing.
- It passes through whatever the agents and tools return, including private content from connectors. It does not redact. Tool args and results go to the UI verbatim (results capped at 64 KiB).
- JSON for args and results is not HTML-escaped on purpose. The consumer must insert it as text. Agent text goes through the Markdown renderer in `internal/desktop` with raw HTML omitted ([D3](../../docs/DESIGN.md)), so agent output cannot inject markup. This package does not sanitise; that guarantee belongs to the consumer.
- Tool-result images (screenshots of the agent computer can show private content) are forwarded as base64 with their media type, at most 4 per result and 8 Mi characters each. They are not validated as images and not redacted. The consumer decides how they are shown ([006 design](../006-desktop-app/design.md)).
- Raw file bytes (file parts) are not forwarded, only name, type and size. A URL on a file part is passed as given, with no validation of scheme or host.
- This spec contains no transcript or backup content. All examples are invented.

## 7. Test plan

Existing tests, in [`internal/chat/chat_test.go`](../../internal/chat/chat_test.go):

| Test | Covers |
|---|---|
| `TestMapArtifactDeltaWithAuthor` | artifact-update becomes one delta; author trimmed; `append` and `partId` copied |
| `TestMapToolCallAndResult` | tool call event fields (id, name, args JSON, summary from `description`, not done); result event done with result text |
| `TestToolsResultShapes` | result shapes: MCP content text items joined with a newline, `isError` flag, `error` field, plain JSON; hidden tool dropped; `Text` returns empty for tool parts |
| `TestToolResultImages` | Anthropic block list and MCP content both yield images (`mediaType`, `data`); base64 and the `[Image: source: ...]` pointer stay out of the result text; `mcp__<server>__<tool>` split into `Server` and `Name` |
| `TestHistoryKeepsResultImages` | a stored call followed by a later result keeps the result's images on the one tool entry, `Done` true |
| `TestHistoryPairsToolCallsWithResults` | one tool entry per call with result attached; order user, tool, agent; text parts joined |
| `TestMapTaskPrefersArtifactsOverHistory` | Task payload event order and artifact preference over history |
| `TestMapStatusStates` | completed, input-required, canceled, auth-required are terminal; working with text is a non-terminal `status` |
| `TestMapIgnoresUserEcho` | user-role message payload gives no events |
| `TestHistoryOrdersTasksAndDedupesArtifacts` | task ordering by timestamp; artifact equal to history reply dropped; id `<task>-<artifact>`; author; history message with only a tool part skipped |
| `TestHistoryKeepsFileParts` | URL and raw file parts: name, URL, media type, size; no bytes |

Consumer-side tests that cover section 4.8 (owned by the desktop component): `TestStabilizeHoldsBackMarkerOnlyLine`, `TestPartStreamSkipsDuplicatesAndFinishesExact` in `internal/desktop/desktop_test.go`, and `TestSendCreatesSessionAndStreamsRenderedUpdates`. `TestReplaySnapshots` in `internal/desktop/replay_test.go` is skipped unless `PIBOT_REPLAY_OUT` is set.

Gaps (no test today):

- Image limits: more than 4 images, an image over 8 Mi characters, an image with empty data. A `mcp__` name without a second separator.
- Bare-list `result` with unknown item types (indented JSON line).

- `Title` (no test in `internal/chat`; it is used in production by `internal/desktop/desktop.go` lines 158 and 239, and covered only indirectly by `TestSessionsTitleUnnamedChats`).
- `Map` with a Message payload (agent role): delta then completed.
- `Map` Task history fallback; Task with only tool artifacts.
- `Map` ArtifactUpdate with mixed tool and text parts; file-only artifact.
- Failed status default text (`Agent task ended: ...`) and `REJECTED`/`FAILED`; input-required text.
- 64 KiB truncation and the suffix; summary truncation at 100 characters and key order; whitespace collapse.
- Tool pairing edge cases: response before call, duplicate ids, missing ids.
- `Files` with an empty filename (URL base name).
- History: synthetic ids for messages without an id, cross-task `seen` de-duplication, artifact with equal text plus files (text cleared, files kept), missing timestamps.
- `Author` with non-string value.
- A real controller trace as a fixture (the RCA used `pibot-probe -trace`; none is stored).

Proof that it works on the live system: `bin/pibot-probe -ask <agent> -trace` prints the raw events; the app transcript of the same session should show the same reply once, with tool cards.

## 8. Rollout and rollback

Pure library code, compiled into `pibot`, `pibot-probe` and the tests. No cluster objects, no migration, no persisted state. Changes ship with the next app build (`make app`). Rollback is reverting the commit and rebuilding. Changes to the mapping rules need a new spec under AGENTS.md §9. Do not change them without checking the kagent controller build the cluster runs (AGENTS.md §4), since the rules depend on its stream shape.

## 9. Open questions

Code and docs disagreements:

1. [`docs/DESIGN.md:69`](../../docs/DESIGN.md) (D4) lists "tool-call parts hidden". The code maps them to `Tool` entries and events; only the three ADK plumbing tools are hidden ([`internal/chat/chat.go:271`](../../internal/chat/chat.go)). D10 ([`docs/DESIGN.md:143-148`](../../docs/DESIGN.md)) describes the current behaviour, so D4 is stale. As-built: tool parts are shown.
2. [`docs/ARCHITECTURE.md:99`](../../docs/ARCHITECTURE.md) says "Go keeps the reply's full text and holds back a line..." under the `chat.Map` flow. That logic is in `internal/desktop/stream.go:19-77`, not `internal/chat`. This spec records it as the consumer contract only.
3. The package comment ([`chat.go:1-4`](../../internal/chat/chat.go)) says the mapping is shared with the iOS client. This spec cannot verify that parity, because the Swift source was not read.

Behaviour that may be unintended (documented as built, for the owner to confirm):

4. `Text` returns empty when any part is a tool part, including a hidden-plumbing tool part, so mixed text-and-tool artifacts lose their text ([`chat.go:251-263`](../../internal/chat/chat.go)). Per D10 the controller sends each tool part as its own artifact, so this may never occur; not verified here.
5. History tool pairing overwrites `Done`, `Result`, `IsError` and `Images` from any later part with the same key, so a late or repeated call part resets a finished card ([`chat.go:226-228`](../../internal/chat/chat.go)).
6. `Map` on a Task ignores history when artifacts hold only tool entries ([`chat.go:138-146`](../../internal/chat/chat.go)).
7. Tool result truncation is by bytes and can split a UTF-8 character ([`chat.go:299-301`](../../internal/chat/chat.go)).
8. Live events carry no files, and `History` is the only place files appear ([`chat.go:108-118`](../../internal/chat/chat.go)).
9. `Map` does not read the update's `last_chunk` flag ([`chat.go:147-156`](../../internal/chat/chat.go)), and the `Message` payload path emits `completed` with no task or context ids ([`chat.go:159-165`](../../internal/chat/chat.go)).
10. Per-message image volume is bounded only per result (4 x 8 Mi characters), not per transcript, so a long session of screenshots can send a large `History` payload to the UI ([`chat.go:90-93`](../../internal/chat/chat.go)). Not verified against real session sizes.
