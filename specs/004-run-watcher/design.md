# 004 Run watcher (`internal/watch`)

Status: Implemented
Updated: 2026-11-15
Covers: [internal/watch](../../internal/watch/watch.go), [tests](../../internal/watch/watch_test.go). Contract with (not specified here): [cmd/pibot/main.go](../../cmd/pibot/main.go), [internal/desktop/desktop.go](../../internal/desktop/desktop.go), [internal/kagent/schedule.go](../../internal/kagent/schedule.go).

This is an as-built spec. It describes what the code does on 2026-11-14. Anything the code does that looks unintended is listed under Open questions, not fixed here. Decision record: [docs/DESIGN.md D6](../../docs/DESIGN.md#d6-notifications-come-from-polling-not-a-push-channel). Component overview: [docs/ARCHITECTURE.md](../../docs/ARCHITECTURE.md) ("Scheduled run to notification").

## 1. Context and problem

Grok bots delivered routine output "in this chat". On kagent, a scheduled run creates a fresh Session and the result sits in that session. kagent has no subscription API for scheduled runs (D6), so the desktop app has to find out that a run finished by asking. `internal/watch` does that: it polls the executions of every schedule, turns each newly finished execution into an `Alert`, keeps a bounded in-memory list, and calls a callback so the app can show a desktop notification.

## 2. Goals and non-goals

Goals:

- Report each scheduled-run execution that reaches a terminal state while the app is running, once.
- Do not replay history when the app starts.
- Give the UI a list of recent alerts with a read flag and an unread count.
- Carry a short plain-text excerpt of the agent's last reply (or the failure reason) so a notification is useful without opening the session.
- Be testable without a cluster: the kagent client is reached through a three-method interface.

Non-goals (all true of the current code):

- No persistence. Alerts and the seen-set live in memory only.
- No delivery for runs that finished while the app was closed.
- No notification code, tray code or UI code in the package. It only calls a callback.
- No filtering by agent, schedule, paused state, manual vs. scheduled trigger, or state beyond "terminal".
- No retry, backoff or error reporting beyond remembering the last error.

## 3. User-visible behaviour

The package itself has no UI. The behaviour below is the package plus its wiring in `cmd/pibot` and `internal/desktop`. Only the watcher parts are normative here.

- **Alert list.** The Alerts tab calls `Service.Alerts()` (`desktop.go:351`), which returns the watcher's list newest first, as `[]watch.Alert`, never nil (empty list instead). Each card shows schedule name, `agent.name`, time (`at`), state pill, the summary, and an Open button when `sessionId` is non-empty.
- **Notification.** For every new alert `cmd/pibot/main.go:68-82` emits the Wails event `alert` (payload: the `Alert`), rebuilds the tray menu, and posts an OS notification: title is the agent name, with ` · <STATE>` appended when state is not `SUCCEEDED`; subtitle is the schedule name; body is `Summary`; thread id is the agent name; notification id is the alert id; user info carries `namespace`, `name`, `sessionId`, `alertId`. A failure to send is logged (`notification: ...`) and otherwise ignored. The alert is already stored by then.
- **Unread.** Unread count = alerts with `Read == false`. The tray shows it as the menu bar label on macOS (empty when 0), in the tooltip on every OS (`pi-bot · N new`, plain `pi-bot` when 0), and in the menu item `Alerts (N new)`; the UI badge increments by one on each `alert` event and is set from the `alerts` event on mark-read.
- **Mark read.** Opening an alert from the Alerts tab, clicking a notification (the app shows its window and emits `open-session` with the notification's user info; a click response with an error is ignored; the UI then calls `MarkRead(alertId)` and opens the session) and the "read all" button call `Service.MarkRead(id)`; `id == ""` marks all. `MarkRead` then emits the Wails event `alerts` with the new unread count. Marking an unknown id is a no-op. There is no "mark unread".
- **At startup.** The first successful poll records every terminal execution it sees and raises nothing. The alert list starts empty and the unread count is 0.
- **Runs finished while the app was closed.** They are not shown and do not notify. They are never backfilled, because the first poll only seeds.
- **Run in progress at startup.** A run not terminal at seed time is not recorded. When it later finishes it alerts normally.
- **Restart.** All state is lost. Everything that finished before the restart is treated as history again.

## 4. Design

### 4.1 Types and interfaces

```go
type Source interface {
    Schedules(ctx context.Context) ([]kagent.Schedule, error)
    Executions(ctx context.Context, scheduleID string, limit int) ([]kagent.Execution, error)
    History(ctx context.Context, agent kagent.Ref, sessionID string) ([]chat.Message, error)
}

type Alert struct {
    ID        string     `json:"id"`        // execution id
    Agent     kagent.Ref `json:"agent"`     // {"namespace","name"}
    Schedule  string     `json:"schedule"`  // schedule name
    State     string     `json:"state"`     // SUCCEEDED | FAILED | TIMED_OUT
    SessionID string     `json:"sessionId"` // may be ""
    Summary   string     `json:"summary"`   // excerpt or failure reason, may be ""
    At        time.Time  `json:"at"`        // execution FinishedAt
    Read      bool       `json:"read"`
}

func New(src Source, notify func(Alert)) *Watcher
func (w *Watcher) Run(ctx context.Context, every time.Duration)
func (w *Watcher) Poll(ctx context.Context)
func (w *Watcher) Alerts() ([]Alert, error)
func (w *Watcher) Unread() int
func (w *Watcher) MarkRead(id string)
func Excerpt(s string, n int) string
```

`*kagent.Client` satisfies `Source`. `New` sets `recent = 5` and an empty seen-set; there are no options. `src` and `notify` are not nil-checked: a nil `notify` panics on the first alert and a nil `src` on the first `Poll`. `notify` is called synchronously from `Poll`, so it must not block for long and must not call back into the watcher in a way that needs a lock held by the caller (the watcher holds no lock while calling `notify`).

`kagent.Execution` fields used: `ID`, `State`, `SessionID`, `FinishedAt`, `Failure`. `State` is the proto enum name with the prefix `SCHEDULED_RUN_EXECUTION_STATE_` removed (`schedule.go:66-77`). `FinishedAt` is the proto `completed_at`, or the zero time when unset. `Failure` is `failure_reason`.

### 4.2 Poll loop (`Run`)

- `Run(ctx, every)` calls `Poll` immediately, then once per `every` tick, until `ctx` is done. It checks `ctx` only between polls, so a `Poll` already in progress is not interrupted unless the Source honours `ctx`.
- `every` must be greater than zero: `time.NewTicker` panics otherwise. `Run` does not validate.
- Interval default: `cmd/pibot/main.go:44` flag `-poll`, default `time.Minute`, "how often to check scheduled runs". Not clamped.
- `Run` is started on the `ApplicationStarted` event as `go watcher.Run(app.Context(), *poll)` (`main.go:157`). It stops when the app context ends. The watcher is not started in tests of `desktop`; `watch.New(nil, nil)` is used there and never polled.
- Poll is sequential: one schedule at a time, no goroutines. If `Poll` takes longer than `every`, `time.Ticker` drops ticks, so polls do not overlap.

### 4.3 One poll (`Poll`)

1. Call `Schedules(ctx)`. Record the result error as `lastErr` (nil on success). On error, return. The seed flag is not touched, so a failed first poll is retried as the first poll. `kagent.Client.Schedules` returns all non-deleted schedules, paused or not, sorted by agent name then schedule name.
2. Set `seeded = true`; remember whether this was the first successful `Schedules` call. Per schedule, `first` is true on that call, or while the schedule is in `unseen` (its `Executions` failed while seeding); a failure with `first` adds it to `unseen`, a success removes it.
3. For each schedule, call `Executions(ctx, schedule.ID, 5)`. On error, record it as `lastErr` and continue with the next schedule. `kagent.Client.Executions` fetches pages of 100 and stops paging as soon as it holds at least `limit` rows, then sorts what it fetched by `CreatedAt` descending and truncates to 5. So "newest 5" is the newest 5 within the pages fetched, which is the whole set only when the server's first page already covers it (more than 100 executions per schedule depends on the server's page order). If a later page fails, the partial rows are returned with the error, and the watcher discards them (it only checks `err`).
4. For each returned execution `e`, in that order:
   - If `!e.Done()` (state not one of `SUCCEEDED`, `FAILED`, `TIMED_OUT`), skip it. It is not recorded as seen.
   - Otherwise mark `e.ID` as seen. If it was already seen, or `first` is true, skip it.
   - Otherwise build an `Alert` (4.4), prepend it to the list, truncate the list to 50, then call `notify(alert)`.

Terminal states: exactly `SUCCEEDED`, `FAILED`, `TIMED_OUT` (`kagent.Execution.Done`). Any other state string (for example `RUNNING`, `PENDING`, or an enum value added later) is treated as unfinished forever.

Which executions count: every execution returned for every listed schedule, including manual ("Run now") executions and executions of paused schedules. `Execution.Manual` is not read.

### 4.4 Alert construction

- `ID` = execution id; `Agent` = schedule's agent; `Schedule` = schedule name; `State` = execution state; `SessionID` = execution session id; `At` = `FinishedAt` (the zero time when the server sent no `completed_at`, serialized as `0001-01-01T00:00:00Z`); `Read` = false.
- `Summary`:
  - `FAILED` or `TIMED_OUT`: the execution's `Failure` string, unmodified (may be empty, not truncated).
  - `SUCCEEDED`: the excerpt of the last agent reply of the run's session (4.5), or `""`.
- The alert is stored before `notify` runs.

### 4.5 Excerpt source and length

For `SUCCEEDED` runs with a non-empty `SessionID`, the watcher calls `History(ctx, agent, sessionID)` (A2A `ListTasks` on the session's context id, via `chat.History`) and walks the messages from the end to the first one whose `Role == chat.RoleAgent`. It returns `Excerpt(msg.Text, 180)`. `History` pages through every task of the session (page size 100, artifacts included, tenant `<namespace>/<name>` of the agent) and `chat.History` flattens them in task-timestamp order. Tool-call messages have `Role == chat.RoleTool` and are skipped by the walk. The first agent message found ends the walk even if its `Text` is empty (a file-only reply), in which case the summary is `""`. It returns `""` when the session id is empty, when `History` returns an error (the error is dropped, not recorded in `lastErr`), or when there is no agent message.

`Excerpt(s, n)` flattens Markdown-ish text to one line of at most `n` runes:

1. Split on `\n`. For each line: trim spaces, then trim any leading run of the characters `#`, `>`, `*`, `-`, `|`, space, then trim spaces again.
2. Drop lines that are empty or start with a code fence (three backticks). Text inside a fence is kept, since only the fence lines are dropped.
3. In kept lines remove every `**`, `__` and backtick.
4. Join kept lines with a single space.
5. If the result has at most `n` runes, return it. Otherwise return the first `n-1` runes, trimmed of trailing whitespace, plus `…` (U+2026). So the output is at most `n` runes after the ellipsis, and may be shorter than `n` after trimming.

`n <= 0` and `n == 1` are not guarded: `n == 0` with a non-empty result would slice `[:-1]` and panic; `n == 1` returns `…`. The only caller uses 180.

### 4.6 Dedup keys

- Key: execution `ID`, unique across schedules. The seen-set is a `map[string]bool` that only grows for the lifetime of the process and is not bounded.
- An execution is marked seen only when it is terminal. A run that flips from `RUNNING` to terminal is reported once on the first poll that sees it terminal.
- A terminal execution cannot be reported again even if its state later changes (for example a `FAILED` row rewritten): the key is only the id.
- `MarkRead` matches on `Alert.ID` (the same execution id).

### 4.7 Alert list

- In memory, newest first by insertion, capped at 50. Older alerts fall off the end. The seen-set keeps their ids, so they do not return.
- Within a single poll, alerts are prepended as they are processed. Schedules are processed in agent/name order and executions newest-created first, so the final order inside one poll batch is the reverse of processing order: the last schedule's oldest execution ends up first. Order across polls is strictly newer polls first.
- `Alerts()` returns a copy of the slice (alerts are values) and the last recorded error. `Service.Alerts` discards that error (`desktop.go:352`), so the UI never sees it.

### 4.8 Concurrency

- One mutex protects `seeded`, `seen`, `alerts`, `lastErr`. It is never held across a `Source` call or across `notify`.
- `Poll` is intended to be called from one goroutine (`Run`). Concurrent `Poll` calls would not corrupt state, but could double-process an execution only between its `markSeen` and its insert; `markSeen` is atomic, so each id is processed by one caller.
- `Alerts`, `Unread`, `MarkRead` are safe to call concurrently with `Poll` from UI and tray goroutines.
- `notify` runs on the poller's goroutine.

### 4.9 Contract with the app (not specified here)

- `main.go` builds the watcher with `client` (the shared `*kagent.Client`) and the notification callback above, then passes the watcher to `desktop.New` and to the tray. The callback uses `tray`, which is assigned after the watcher; `refreshAlerts` is nil-safe (`main.go:203`), and the watcher does not run until `ApplicationStarted`.
- Tray rebuild reads `Unread()`. The tray is rebuilt on each new alert and on agent refreshes, not on `MarkRead`, so the tray count can lag after a mark-read until the next rebuild.
- `kagent.Client.SetURL` swaps the connection atomically; the watcher holds the same client and uses the new endpoint from its next call (see failure modes).

## 5. Failure modes

| Situation | Behaviour |
|---|---|
| `Schedules` fails | `lastErr` set, poll abandoned, nothing else changes. If it was the first poll, the next successful poll is the seed. |
| `Executions` fails for one schedule | `lastErr` set, that schedule skipped, others continue. `lastErr` stays set until the next poll starts (the next `Schedules` call overwrites it with its own result). |
| `Executions` fails during the seed poll | That schedule is remembered as not seeded (`unseen`). Its next successful `Executions` call seeds it instead of alerting, so old runs are not replayed (`TestFailedSeedDoesNotReplayOldRuns`, since 2026-11-15). |
| `History` fails or has no agent message | Alert is still created and notified, with an empty `Summary`. Error not recorded. |
| `notify` slow | Delays the rest of that poll and the next tick; ticks are dropped, not queued. |
| More than 5 executions of one schedule finish between two polls | Only the 5 newest by `CreatedAt` are seen. The rest are never reported. |
| New schedule created while the app runs | Its terminal executions (up to 5 newest) are reported on the next poll, because `first` is false. |
| Endpoint switched in Settings | The next `Schedules`/`Executions`/`History` call goes to the new endpoint. The seen-set, alert list and `seeded` are kept. Execution ids from the new endpoint are new, so if it is a different kagent, its finished runs (up to 5 per schedule) are reported as alerts. Alerts from the old endpoint stay in the list. If the new endpoint is a replica of the same database, ids match and nothing is reported. |
| Hung request | Since 2026-11-15 `Run` gives each poll a context with a deadline of one interval (`context.WithTimeout(ctx, every)`), so a stalled connection ends that poll and the next one runs on time. The gRPC-Web HTTP client itself still has `Timeout: 0` (`kagent.SetURL`); a direct `Poll` call has only the caller's context. |
| Errors visible to the user | None. `lastErr` is stored and returned by `Alerts()` but not shown. Only the log line `notification: ...` is written, and only for notification send failures. |

## 6. Security and privacy

- Alerts contain the agent's last reply, which can hold private mail, calendar, finance or travel content (AGENTS.md §2). The excerpt (at most 180 runes) is held in process memory, passed to the OS notification centre, and emitted to the webview. Notification text can appear on the lock screen and in the OS notification history, which this package does not control.
- Nothing is written to disk or logged by the package. The `notification:` log line prints only the send error.
- No credentials are handled in the package. The kagent token (`KAGENT_TOKEN`) is owned by `kagent.Client`.
- The summary is plain text (Markdown markers stripped), not HTML. The UI renders it with `el("p", ...)` text, not Markdown.
- Specs and tests must not contain backup or transcript content. The test fixtures use invented text.
- Reads only: the watcher calls list/get RPCs and never triggers, pauses or edits a schedule.

## 7. Test plan

Existing tests in `internal/watch/watch_test.go` (stdlib `testing`, an in-file `fakeSource`, no cluster):

- `TestPollNotifiesOnlyNewFinishedRuns`: seed poll with one old `SUCCEEDED` run notifies nothing; a new `SUCCEEDED` run notifies once with the excerpt `Сьогодні 09:00 Standup`, agent and id; a `RUNNING` execution does not notify; when it becomes `FAILED` with `Failure: "timeout"` it notifies once with summary `timeout`, and a further poll does not repeat; `Unread() == 2`; `MarkRead("new")` leaves 1.
- The in-file `fakeSource` returns one schedule (`s1`, agent `kagent/chief-of-staff`), executions from a map it keeps by schedule id, and for every `History` call the same two messages (a user message and an agent message `## Сьогодні\n- **09:00** Standup`). It ignores `ctx` and `limit` and never returns errors.
- `TestExcerpt`: heading, code fence and bold stripping into one line; rune-based truncation (`абвгдеє`, 4 gives `абв…`).

Desktop tests construct `watch.New(nil, nil)` only as a placeholder and do not exercise polling.

Gaps (no test today):

- `TIMED_OUT` handling; `MarkRead("")` (all); unknown id.
- 50-alert cap and ordering within one poll.
- Failed `Schedules` on the first poll (seed retried); failed `Executions` during seed (the replay behaviour in section 5).
- `History` error, empty `SessionID`, no agent message.
- Schedule added after seed.
- More than 5 executions between polls.
- `Run`: immediate first poll, stop on context cancel, panic on zero interval.
- Excerpt with `n <= 1`, lines made only of markers, empty input.
- Race detector run (`go test -race`) with concurrent `MarkRead`/`Alerts` during `Poll`.
- Cluster smoke test: trigger a schedule with `TriggerScheduledRun` (or Run now) while the app is open and confirm one notification and one alert.

## 8. Rollout and rollback

- Ships inside the desktop app (`make app`). There is no cluster object, migration or config. The only knob is the `-poll` flag.
- Cluster load: one `ListScheduledRuns` plus one `ListScheduledRunExecutions` per schedule per poll, and one `ListTasks` per new successful run. With 44 schedules and the default interval that is 45 read calls per minute.
- Rollback: revert the change and rebuild the app. State is in memory, so nothing needs cleaning up. Setting a very long `-poll` is the only way to quiet it without code changes (there is no off switch).

## 9. Open questions

Code vs. docs:

1. `docs/DESIGN.md:87` says "Each new terminal execution becomes an in-memory alert". The code reports at most the 5 newest executions per schedule per poll (`watch.go:50`, `schedule.go:143`), so a burst of more than 5 is lost. Same wording in `docs/ARCHITECTURE.md:50`.
2. `docs/DESIGN.md:85` and `docs/ARCHITECTURE.md:116` say "every minute". The interval is the `-poll` flag, default one minute (`cmd/pibot/main.go:44`).
3. `docs/ARCHITECTURE.md:126` and `docs/DESIGN.md:87` describe the in-memory list but not the 50-alert cap (`watch.go:96`).
4. `watch.go:1-3` package comment says a finished run "becomes a macOS notification"; the package only calls a callback, and notifications are built for Windows and Linux too (docs/ARCHITECTURE.md §6).
5. `docs/ARCHITECTURE.md:112-122` shows the excerpt call and the notification for every execution; in code the `History` call happens only for `SUCCEEDED`, and failures use `Failure` text.

Behaviour to decide (not fixed here):

6. ~~Failed `Executions` during the seed poll causes old runs to alert on the next poll.~~ Resolved 2026-11-15: such schedules are seeded on their next success.
7. A schedule added after launch alerts for its existing finished runs (same cause).
8. Manual runs and runs of paused schedules alert. `Execution.Manual` is ignored.
9. `Alerts()` returns `lastErr` but `desktop.Service.Alerts` drops it (`desktop.go:352`), so poll failures are invisible. A tray or UI "disconnected" hint is not implemented.
10. ~~No timeout on watcher RPCs.~~ Resolved 2026-11-15: each poll has a one-interval deadline. The HTTP client still has `Timeout: 0` (`kagent.SetURL`).
11. The tray label is not refreshed on `MarkRead` (`desktop.go:357-360` emits `alerts` but does not call the tray).
12. Endpoint switch keeps the seen-set and alert list; whether to reset them on `SetURL` is undecided.
13. `Run` panics for `every <= 0` and `Excerpt` for `n == 0`; no validation of the `-poll` flag.
14. Runs finished while the app is closed are not covered. The Telegram channel (AGENTS.md §6) is meant to cover that and does not exist yet.
