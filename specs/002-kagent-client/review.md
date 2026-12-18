# Review of 002 kagent client (design.md)

Reviewed: 2026-11-14, fresh-eyes pass against `internal/grpcweb/grpcweb.go`, `internal/kagent/{kagent,agent,schedule,harness}.go`, `cmd/pibot-probe/main.go`, and the pinned kagent protos in the Go module cache (no network, no cluster, `backup/` not read).

Checked clean: header (Status/Updated/Covers), section order against AGENTS.md section 9.3, no em-dashes, no secrets, no backup content, wire format, 64 MiB frame cap, trailer handling, every method-to-RPC row, paging constants, harness-icon rules, probe flags and defaults, test names.

| Id | Severity | Claim | Evidence | Resolution |
|---|---|---|---|---|
| R1 | med | 4.5: "After a context cancellation the iterator ends silently". Wrong: only the "no final state" error is suppressed. A cancel mid-read surfaces as a yielded `grpcweb: read frame: context canceled` (or the `Do` error). | `kagent.go:219-232` (`Send`), `grpcweb.go:147-157` | fixed in design.md 4.5 |
| R2 | med | 3.4: exit 1 listed only "transport or decode error" for smoke mode. The client-side `kagent: chat ended without a final task state` and the 5 minute deadline also exit 1. | `kagent.go:233`, `pibot-probe/main.go:23,82` | fixed in design.md 3.4 |
| R3 | low | 3.3: undocumented that a stream error kills the run before any `reply:` line is printed, and how `chat.Title` shapes the session name (re-implementer needs it). | `pibot-probe/main.go:70-93`, `chat.go:367-373` | fixed in design.md 3.3 |
| R4 | low | 4.1: trailers-only path also yields `bad grpc-status` as a plain error; not stated. | `grpcweb.go:127-129,196-200` | fixed in design.md 4.1 |
| R5 | med | 4.3 `Executions`: sort happens after the limit cut-off, so "newest `limit`" depends on the server returning newest first. Not stated. | `schedule.go:128-146` | fixed in design.md 4.3 (assumption marked unchecked) |
| R6 | low | Paging note did not say `Agents` discards partial pages and `History` returns nil on error. | `kagent.go:96-103,203-209` | fixed in design.md 4.2 |
| R7 | low | 4.4: a `subAgent` object without a name appends an empty string (spec said "with `subAgent.name`"). | `agent.go:57-59` | fixed in design.md 4.4 |
| R8 | low | 4.5: `Terminal()` kinds and the event kinds list were not given, though the "no final state" rule depends on them. | `chat/chat.go:85-110` | fixed in design.md 4.5 |
| R9 | med | Open question 7 (other terminal execution states) is not an open question: the pinned proto has only UNSPECIFIED, PENDING, RUNNING, SUCCEEDED, FAILED, TIMED_OUT. | `kagent/go@v0.0.0-20261021161150-8392184232e9/api/gen/kagent/api/v1/scheduled_runs.pb.go:32-37` | fixed: removed from Open questions, resolved in 4.2 |
| R10 | low | Open question 2 cited `ARCHITECTURE.md:226-227`; the omitted-create rows are at 224-227 (226 is Session). | `docs/ARCHITECTURE.md:224-227` | fixed in design.md |
| R11 | low | Open question 3 cited `ARCHITECTURE.md:228` (that is the A2A row, no "asleep/awake") and `DESIGN.md:155-170`. The wording is at `DESIGN.md:165`; ARCHITECTURE only says "panel's Computer state" at 226. | `docs/DESIGN.md:165`, `docs/ARCHITECTURE.md:226` | fixed in design.md |
| R12 | low | Open questions 1 and 5 overlap on probe configuration (token vs `-url` env). Distinct facts (token, URL, namespace) but could be merged. | `pibot-probe/main.go:23`, `cmd/pibot/main.go:57,320` | left for author: merging is editorial |
| R13 | low | Open question 4 (path layout on 8083) and question 6 (empty etag behaviour) cannot be verified from code; they are genuine, citation present (`kagent.go:55`, `schedule.go:21`). Q6 does not show where the app round-trips a Schedule through JSON. | `kagent.go:SetURL`, `schedule.go:21` | left for author: needs cluster or `internal/desktop` check (spec 005) |
| R14 | low | Failure modes sit in their own section 5 rather than inside "Design" as 9.3 lists. Order of all other sections matches. | `AGENTS.md` 9.3 | left for author: cosmetic, content is present |
| R15 | low | `go.mod` pin vs 4.2/4.3 "alpha17 names": the spec relies on the code comment only for `SessionState` values; verified against `runtime.pb.go:29-35` (UNSPECIFIED, CREATING, READY, SUSPENDED, FAILED, DELETING, DELETED). | `runtime.pb.go:29-35` | no change needed, spec is correct |
