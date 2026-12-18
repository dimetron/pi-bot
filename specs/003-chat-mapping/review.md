# Review: 003 chat mapping

Reviewed: 2026-11-14. Scope: `design.md` against `internal/chat/chat.go`, `internal/chat/chat_test.go`, `internal/desktop/stream.go`, `internal/desktop/desktop.go` and `internal/kagent/kagent.go`. Header, section order (AGENTS.md §9.3), plain English, no em-dashes and no backup content were checked and are fine.

Verified as correct (no finding): all field names and JSON tags, event kinds, `Map` rules for the four payloads, hidden tool names, the 64 KiB cut and suffix, summary key order and 100-rune limit, result extraction order, status mapping and default text, history ordering and de-duplication rules, marker-line regex, and all nine `chat` test names plus the desktop test names.

| ID | Severity | Claim | Evidence | Resolution |
|---|---|---|---|---|
| R1 | med | Spec quoted the error as `chat ended without a final task state`; the real text has the prefix `kagent: ` | `internal/kagent/kagent.go:265` | fixed in design.md (4.8) |
| R2 | med | `Client.History` contract was one clause; a re-implementer would miss page size 100, tenant, context id, `include_artifacts`, the 1000-page cap, the repeated-token error and the all-or-nothing error return | `internal/kagent/kagent.go:37-38, 208-222, 275-288` | fixed in design.md (4.8) |
| R3 | med | Consumer contract omitted that a duplicate delta is not forwarded at all, that stream errors become the shown error or `Stopped.`, and that `Stop` skips the server cancel when no task id was seen | `internal/desktop/desktop.go:259-285, 298-310` | fixed in design.md (4.8) |
| R4 | low | Gap list said `Title` is only used by desktop tests; it is used in production | `internal/desktop/desktop.go:158, 239` | fixed in design.md (7) |
| R5 | low | 4.4 said only `Name` defaults to empty when absent or not a string; `id` does the same | `internal/chat/chat.go:272` | fixed in design.md (4.4) |
| R6 | low | 4.7 step 3 did not say reply text is recorded even if the message is skipped for a duplicate id | `internal/chat/chat.go:195-209` | fixed in design.md (4.7) |
| R7 | low | Closing paragraph of 4.7 on mixed tool and text artifacts was confusing | `internal/chat/chat.go:211-232, 238-250` | fixed in design.md (4.7), reworded |
| R8 | low | Open question 3 was not a disagreement (it said "No disagreement") | former item 3 | fixed in design.md (removed, list renumbered 1-9) |
| R9 | low | Open question 10 cited `append` on the Task payload, which has no such field | `internal/chat/chat.go:115-133` | fixed in design.md (now item 9, cites `last_chunk` and the Message path) |
| R10 | low | Open question 1 cited `DESIGN.md:146`, which is a bullet inside D10 rather than the cited sentence | `docs/DESIGN.md:143-148` | fixed in design.md (range cited) |
| R11 | low | Open questions 6 (tool-only artifacts ignore history) and 5/4 partly repeat items in section 5 | design.md section 5 | left for author: they are cross-referenced on purpose; the owner may merge them |
| R12 | low | Open question 4 (iOS parity) is unverifiable by design since the Swift source was not read | `internal/chat/chat.go:1-4` | left for author: needs someone to compare with `LiveKagentService.swift` |
| R13 | low | `ARCHITECTURE.md:99` cite in open question 2 and `stream.go:19-77` range were not re-checked beyond line existence | `docs/ARCHITECTURE.md:99`, `internal/desktop/stream.go:19-77` | left for author: citations exist and match; ranges may drift |

## Drift update 2026-11-14 (evening)

Scope: `design.md` re-read against `internal/chat/chat.go` and `chat_test.go` as of the evening. No code was changed.

| Area | What changed in code | What changed in the spec |
|---|---|---|
| Tool images | `Tool.Images`, new `Image` type, limits of 4 images and 8 Mi base64 characters each (`chat.go:81-93`) | Goals, 2 non-goals, 3, 4.2 (`Tool`, `Image`), 6 and 5 now describe images and their silent drop |
| Result extraction | `result()` handles a bare list (Anthropic blocks) and `{content: [...]}`, switches on item `type`, drops the `[Image: source: ` pointer, joins text items with a newline instead of concatenating (`chat.go:321-363`) | 4.4 "Result extraction" step 3 rewritten; test table says text items are joined with a newline |
| MCP tool names | `mcp__<server>__<tool>` split into `Tool.Server` and `Name`, before the hidden-tool check (`chat.go:286-293`) | 3, 4.2 and 4.4 describe `Server` |
| History pairing | a later result also overwrites `Images` (`chat.go:227`) | 4.4 pairing and consequences list `Images` |
| Tests | new `TestToolResultImages`, `TestHistoryKeepsResultImages`; `TestToolsResultShapes` expects `a\nb` | test table and gaps updated |
| Citations | all functions moved down by 13 to 30 lines | open questions 1, 4-9 re-cited (`chat.go:271`, `251-263`, `226-228`, `138-146`, `299-301`, `108-118`, `147-156`, `159-165`) |
| Open questions | none resolved | added 10 (image volume per transcript is not bounded); numbering has 10 after 9 |

## Review of drift update

Fresh-eyes check of the evening drift against `internal/chat/chat.go` and `chat_test.go`. `CGO_ENABLED=1 go test ./internal/chat/ ./internal/desktop/ ./internal/settings/ ./cmd/pibot/` passes. No em-dashes, token values or backup content found.

| id | severity | claim | evidence | resolution |
|---|---|---|---|---|
| R1 | low | Step 3 of result extraction says `IsError` is only the step 1 flag when `result` is neither a list nor a content struct. | `chat.go:331-337`: `result.isError` is ORed in before the `items == nil` check, so a struct `result` without a content list also sets `IsError`. | Fixed in design.md (step 3, last bullet). |
| R2 | none | `Tool.Images`, `Image`, caps 4 and 8 Mi characters. | `chat.go:81-93`, `349`. | Verified, no change. |
| R3 | none | `mcp__<server>__<tool>` split before the hidden check; no second separator leaves the name whole. | `chat.go:286-293`. | Verified. |
| R4 | none | Anthropic bare list, `{content: [...]}`, `source.media_type`, `[Image: source: ` drop, join with newline. | `chat.go:321-363`; `TestToolsResultShapes` expects `a\nb`. | Verified. |
| R5 | none | History pairing overwrites `Images` too. | `chat.go:226-228`. | Verified. |
| R6 | none | Test names `TestToolResultImages`, `TestHistoryKeepsResultImages`; the image-limit gaps. | `chat_test.go:200, 234`; no limit test exists. | Verified. |
| R7 | none | Re-cited open questions 1, 4-9 and new question 10. | `chat.go:271, 251-263, 226-228, 138-146, 299-301, 108-118, 147-156, 159-165, 90-93` all match. Question 10 is not a duplicate of any other question. | Verified, no change. |

Counts: high 0, med 0, low 1 (fixed), none-findings verified 6.
