# Review of 004 Run watcher design

Reviewed: 2026-11-14, against `internal/watch/watch.go`, `internal/watch/watch_test.go`, `cmd/pibot/main.go`, `internal/desktop/desktop.go`, `internal/kagent/{schedule,kagent}.go`, `internal/chat/chat.go`, `cmd/pibot/frontend/app.js`.

Result: the spec is accurate on defaults, limits, states, ordering, error handling, JSON fields, test names and line citations. Header and section order follow AGENTS.md §9.3. No em-dashes, no backup content. All 14 open questions were checked and are real and distinct. Eight findings, none a contradiction of the code.

| id | severity | claim | evidence | resolution |
|---|---|---|---|---|
| R1 | med | 4.1 said `Executions` "fetches pages of 100 and truncates after sorting", implying a true newest-5 across all pages. | `internal/kagent/schedule.go:143-157`: paging stops once `len(out) >= limit`, so sorting covers only the fetched pages; partial rows come back with an error. | fixed in design.md (4.1 rewritten) |
| R2 | med | 4.5 omitted what the history walk does with tool messages, file-only agent replies and paging. | `internal/chat/chat.go:24-29,195-230`; `internal/kagent/kagent.go:208-223`: tool messages are `RoleTool`; a file-only agent message has empty `Text` and ends the walk with `""`; paging at 100 with the agent tenant. | fixed in design.md (4.5) |
| R3 | med | 3 did not describe the notification click path or the tray `Alerts (N new)` item and the 0-unread tooltip/label. | `cmd/pibot/main.go:137-147,215-218,238-242`; `app.js:1037-1040`. | fixed in design.md (3, unread and mark-read bullets) |
| R4 | low | 4.4 did not say `At` is the zero time when `completed_at` is missing. | `internal/kagent/schedule.go:72-74`; `watch.go:90`. | fixed in design.md (4.4) |
| R5 | low | 4.1 did not say `New` does not nil-check `src` or `notify`. | `watch.go:44-46,60,100`. | fixed in design.md (4.1) |
| R6 | low | 7 did not describe the test fake (single schedule, fixed History, ignores ctx/limit, no errors), a test helper that the standard says to document. | `watch_test.go:11-26`. | fixed in design.md (7) |
| R7 | low | Open question 3 cited `docs/DESIGN.md:92`, which is the "Cost" bullet about closed-app runs, not the in-memory list. | `docs/DESIGN.md:87,92`. | fixed in design.md (now cites `DESIGN.md:87`) |
| R8 | low | Failure modes are a top-level section 5 instead of living inside "Design" as §9.3 lists them. The order of the §9.3 headings is still respected. | AGENTS.md §9.3. | left for author: a structural choice, content is complete, moving it would renumber every cross-reference |

Checked and found correct (no action): `Run` immediate first poll and ticker panic on `every <= 0` (`watch.go:50-61`); `-poll` default `time.Minute` (`main.go:44`); `go watcher.Run(app.Context(), *poll)` (`main.go:157`); seed logic and `first` per poll (`watch.go:76-87`); terminal states (`schedule.go:41-43`); 50-alert cap (`watch.go:95-98`); newest-first prepend ordering; `Excerpt` algorithm and `n <= 1` behaviour (`watch.go:166-180`); `Alerts()` copy and dropped error (`desktop.go:351-354`); `MarkRead` emit (`desktop.go:357-360`); tray not rebuilt on `MarkRead`; `Timeout: 0` (`kagent.go:59`); 30 s desktop timeout (`desktop.go:79`); `watch.New(nil, nil)` in desktop tests; test names and the `абв…` case.


## Code review 2026-11-15

Fresh-eyes review of the code (Go, frontend, spec drift). Severity is the reviewer's; resolution is what changed.

| # | Severity | Finding | Resolution |
|---|---|---|---|
| C1 | medium-high | Polls had no deadline and the HTTP client has `Timeout: 0`, so one stalled request stopped all alerts until restart. | Fixed: `Run` gives each poll `context.WithTimeout(ctx, every)`. |
| C2 | low-medium | A failed `Executions` during the seed poll replayed up to 5 old runs as new alerts on the next poll. | Fixed: per-schedule `unseen` set (`TestFailedSeedDoesNotReplayOldRuns`). |
