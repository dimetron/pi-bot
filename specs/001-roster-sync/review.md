# Review of design.md (001 roster sync)

Reviewer: fresh-eyes code-detail audit, 2026-11-14. Checked against `internal/roster/`, `cmd/pibot-sync/main.go`, `internal/kagent/{kagent,schedule,agent}.go`, `internal/grpcweb/grpcweb.go`. `go test ./internal/roster/` passes and all 11 test names in the spec exist.

Structure check: header (Status, Updated, Covers) present; sections follow AGENTS.md 9.3 order; no em-dashes; no backup content; no prompt text from `roster.yaml`. Section 9 file:line cites were checked and are real (`sync.go:38-39,78,126`, `roster.go:73`, `ARCHITECTURE.md:279`, `AGENTS.md:229,239`).

| Id | Severity | Claim or gap | Evidence | Resolution |
|---|---|---|---|---|
| R1 | med | 3.3 said every failure exits 1; bad flag exits 2 (`-h` exits 0) | `cmd/pibot-sync/main.go:26` (`flag.Parse`, ExitOnError) | fixed in design.md |
| R2 | med | Open question 2 (AGENTS.md says "25 + claude, codex" vs 27) is not a disagreement: 25 + 2 = 27, matches `load_test.go:12`, ARCHITECTURE and the 44-schedule count | `AGENTS.md:69`, `load_test.go:11-12` | fixed in design.md (entry removed, rest renumbered) |
| R3 | med | Test table overclaimed: `TestPlanUpdatesChangedSchedulePreservingPause` "updated schedule remains paused"; the test only counts updates and the fake `UpdateSchedule` stores nothing | `roster_test.go:164-177`, fake at `:41-44` | fixed in design.md |
| R4 | med | Update sends the full rendered object; labels or annotations present in the cluster but not rendered are not carried over (for example an app-set pinned label). Not stated | `sync.go:131-161`, `agent.go:176-186` | fixed in design.md as an as-built note; server replace-vs-merge semantics unverified, left as a hedge |
| R5 | low | Cron check detail: empty pieces dropped (a field of only `-` passes), `Atoi` accepts `+5`, `5-1` passes | `roster.go:156-163` | fixed in design.md |
| R6 | low | Token transport not stated (Bearer header), no per-call HTTP timeout (context is the only deadline), `-url` trims all trailing slashes not one | `grpcweb.go:123-124`, `kagent.go:56-58` | fixed in design.md |
| R7 | low | Paging constants (100 per page, 1000 pages, repeated-token error) and result sort order not documented | `kagent.go:37-38,275-288`, `schedule.go:80-98` | fixed in design.md |
| R8 | low | Output padding is right-padded (`%-9s`), spec said "left-padded" | `sync.go:33` | fixed in design.md |
| R9 | low | Adopted entries still have tools, harness and egress validated though never rendered; duplicate YAML keys error; empty roster is valid; schedule key collisions resolve to last row; update re-sends timeout only when non-zero | `roster.go:111-123`, `sync.go:49-52`, `schedule.go:61-67` | fixed in design.md |
| R10 | low | Test gaps: no tests for the kagent client calls used by the sync | `internal/kagent/*_test.go` has none for schedules/Get objects | fixed in design.md (added to 7.2) |
| R11 | low | Behaviour questions in section 9 had no file:line, one entry ("go vet not run") was not a question; `go test` was run in this review and passes | n/a | fixed in design.md (cites added, entry removed) |
| R12 | low | Open question 5 (roster header comment) lacked a cite | `deploy/roster.yaml:3-4` | fixed in design.md |
| R13 | low | Open question 2 (`Plan` comment "never edits adopted agents") is borderline: the comment is about agents, schedules for adopted agents are intended per AGENTS.md 4.2. Kept as a wording mismatch | `sync.go:38-39` | left for author: judge whether it belongs in the list or is just a comment fix |
| R14 | low | Open question 4 cited AGENTS.md section 3 for connectors; only 5.1 says so | `AGENTS.md` 5.1 | fixed in design.md |
| R15 | low | `deploy/egress.yaml` exists (checked in `ls deploy`) but its policy names were not cross-checked against `DefaultSettings.Egress` (`github-egress`, `linear-egress`) | `roster.go:68` | resolved by the orchestrator (2026-11-14, read-only `kubectl get egresspolicy`): both policies exist in the cluster but are not defined in `deploy/egress.yaml`, so the roster depends on pre-existing cluster objects. Added as an open question in design.md |
| R16 | low | Spec says live-cluster results (22 agents, 88 unchanged) only via AGENTS.md; the spec does not repeat them | n/a | no action |

Verified correct without change: flag names and defaults, 5-minute timeout, KAGENT_TOKEN env, output formats and plan summary line, validation messages and order, known tools/harnesses sets, DNS-1123 pattern and 63 limit, 32 KiB prompt limit, labels and annotations (always three), tools rendering, egress ordering and dedup, plan algorithm, group preservation, pause preservation, foreign-object skip, resourceVersion re-read at apply, subset rules, request id format and 128 cap, Apply failure handling, test names.


## Code review 2026-11-15

Fresh-eyes review of the code (Go, frontend, spec drift). Severity is the reviewer's; resolution is what changed.

| # | Severity | Finding | Resolution |
|---|---|---|---|
| C1 | medium-high | `Plan` created or overwrote schedules on an agent it had just skipped as foreign (slug clash with a cluster agent), breaking "never modify foreign objects". | Fixed: schedules of a foreign template or Agent are `skip` (`sync.go`, `TestPlanLeavesSchedulesOfForeignAgentsAlone`). Live dry run: 0 create, 0 update, 92 unchanged. |
| C2 | medium | `subset` checks one way only: dropping the last egress policy or `pinned` from the roster was `unchanged`, so an egress grant was never revoked. | Fixed: `egressPolicyRefs` is always rendered (empty list), and `droppedLabel` flags `pi-bot/` labels the roster no longer sets (`TestPlanRevokesDroppedEgressAndPin`). |
| C3 | low-medium | A sync overwrites cron, time zone and prompt edited in the app or kagent UI. | Open: by design git is the source of truth for those fields; a last-synced hash would be needed to detect edits. |
