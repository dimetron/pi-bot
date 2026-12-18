# Review of 006 (desktop app shell and UI)

Reviewed 2026-11-14 against `cmd/pibot/main.go`, `cmd/pibot/frontend/*`, `Makefile`, `build/*`, `.dockerignore`. `CGO_ENABLED=1 go test ./cmd/pibot/` passes. Format checks: header (Status/Updated/Covers) present; section order matches AGENTS.md §9.3 (failure modes are a separate section 5 instead of inside Design, accepted); no em-dashes remain (one literal U+2014 UI glyph was reworded); no backup content; links to `../005-desktop-service/design.md`, `../100-.../brief.md` and the RCA resolve.

Verified without findings: window sizes and hooks, group label algorithm, group/agent sort, move menu, chats grouping/naming/delete, tool card states, Mermaid zoom steps and fit rules, panel tabs, tray order and label rules, notification options, localStorage keys, flag/env/settings precedence, Makefile targets, Dockerfile, plist, desktop entry, test names.

| id | severity | claim | evidence | resolution |
|---|---|---|---|---|
| R1 | med | Settings window title not stated; spec only said the page heading `Settings` | `main.go:112` (`Title: "pi-bot Settings"`), `settings.html:6` | fixed in design.md (3.1) |
| R2 | med | Section 3.18 said the panel's "cached agent, activity and library are cleared" and the group state is silent. Code only nulls `panel.agent`, empties two DOM lists, leaves panel name, avatar, `panel.data`, `panel.library`; header avatar not reset; in-memory `state.group` drops to all (storage kept) | `app.js:1059-1076`, `app.js:148` | fixed in design.md (3.18) |
| R3 | med | Chat event table implied each `kind` acts independently; code is an if/else chain so `error` is ignored when kind is `delta`, `tool` or `status` with text | `app.js:873-899` | fixed in design.md (3.10) |
| R4 | low | Notification title said "agent name"; it is the slug (`Agent.Name`) | `main.go:56-60` | fixed in design.md (3.20) |
| R5 | low | `Use default` interim text `Restoring the default…` and error handling missing | `settings.js:62-65` | fixed in design.md (3.17) |
| R6 | low | Alerts view: load failure becomes empty state with no toast; `MarkRead` failure aborts Open silently; avatar fallback | `app.js:1002-1015, 1025-1028` | fixed in design.md (3.15) |
| R7 | low | Schedules view: guard rethrows so failures also hit `unhandledrejection` logging; executions load failure becomes empty | `app.js:89-96, 940-957, 972-973` | fixed in design.md (3.14) |
| R8 | low | Mermaid toolbar: opacity 0.55 until hover, source mode hides `−`/level/`+`, zoomed frame `max-height: 70vh` were undocumented | `style.css:335-341` | fixed in design.md (3.12) |
| R9 | low | Toast position, width and colour missing | `style.css:260-269` | fixed in design.md (3.22) |
| R10 | low | Panel cache reset is by agent object identity, so an agent list reload also resets it; chat open only refreshes Computer; switch toggle re-renders without `AgentPanel` | `app.js:432-436, 495-500, 359` | fixed in design.md (3.13) |
| R11 | low | `go test ./cmd/pibot/` fails without `CGO_ENABLED=1` (Wails build guard); spec implied plain test run | observed; `Makefile:1` | fixed in design.md (7) |
| R12 | low | `build/windows/wails.exe.manifest` content and `info.json` Comments/copyright not documented | `build/windows/*` | fixed in design.md (4.6) |
| R13 | low | Em-dash character appeared in spec (UI placeholder glyph) | design.md line 213 | fixed in design.md (reworded as U+2014) |
| R14 | low | Platform table claims Windows toast and Linux D-Bus notifications; not verifiable from this repo | design.md 4.5 | fixed in design.md (marked inferred) |
| R15 | med | Open question 6 cited `docs/ARCHITECTURE.md:52` for sidebar tabs; that line is the Agent panel row. Sidebar text is at `:132` | `docs/ARCHITECTURE.md:52,132` | fixed in design.md (open question 6) |
| R16 | low | Open questions 8 (badge not loaded at start) duplicated 5, and 10 (Linux no tray host) duplicated failure-mode row and 3.19 inference | design.md old Q5/Q8, Q10, section 5 | fixed in design.md (8 merged into 5, 10 removed; list renumbered to 9) |
| R17 | low | Open question 7 lacked a code citation | `app.js:135` | fixed in design.md |
| R18 | low | Open question 9 (spec 100 would remove the tab) is a coupling note, not a question about code | design.md Q9 | left for author: harmless cross-reference, author may move it to the header "Related decisions" line |
| R19 | low | Failure modes live in section 5, not inside Design as §9.3 lists them | AGENTS.md §9.3 | left for author: order is otherwise correct and the content is complete; renaming is a style choice |
| R20 | low | Spec 3.4 and 3.5 do not give group button CSS size limits (`min-width 22px`, `max-width 30px`, height 24 px, wrap) or row/avatar pixel sizes | `style.css:94-102` | left for author: cosmetic, not needed to re-implement behaviour |
| R21 | low | Frontend CSS details (spacings, colours beyond accent/ok/warn/bad, dark palette values) are not in the spec | `style.css` | left for author: the spec scopes to behaviour; a re-implementer would need the stylesheet |

## Drift update 2026-11-14 (evening)

Scope: `design.md` re-read against `cmd/pibot/main.go`, `cmd/pibot/frontend/{index.html,app.js,style.css,settings.html,settings.js}`. `CGO_ENABLED=1 go test ./cmd/pibot/` was re-run for the test names. No code was changed. Agent computer behaviour is owned by [007](../007-agent-computer/design.md) and is only listed here.

| Area | What changed in code | What changed in the spec |
|---|---|---|
| Tool display | `transcriptNodes` folds consecutive tool messages into a collapsed `Used N tools` group (`toolGroup`, `updateGroup`); live turns keep a current group that a text bubble or screenshot ends (`app.js:733-780, 982-1003`) | 3.9, 3.10 and 3.11 rewritten (group label rules, live and stored behaviour, card tooltip with server); 3.11 retitled |
| Screenshots | `shotPreview` and `openLightbox` show tool images below the group, click to enlarge, Escape closes (`app.js:782-812`) | new 3.11 subsection; 6 gets an Images bullet |
| Library | image items render as thumbnail rows that open the lightbox (`app.js:607-618`) | 3.13 bullet |
| Agent panel | Computer section has an agent computer card for agents with the `mcp-desktop` tool (`app.js:530-550`) | one row in 3.13 pointing to 007 |
| Windows | Settings window 580 x 740, min 460 x 420; new `agent-computer` window created on demand and dropped when closed (`main.go:123-125, 138-168`) | 3.1 table and bullets |
| Settings window | second form for the agent computer, new calls and the `open-agent-computer` event (`settings.html:28-44`, `settings.js:73-97`) | 3.17 one bullet and call list; 4.3 call and event tables |
| Tray | new item `Agent computer…` before `Settings…`; `trayMenu.openComputer` (`main.go:206-208, 312`) | 3.19 list renumbered; 4.4 struct |
| Secrets and storage | settings file holds the agent computer URL and token | 6 Secrets bullet, 8 rollback |
| Citations | handlers and helpers moved (`app.js:1126, 1151, 1162-1163, 699, 1130-1146`; `main.go:298, 310`) | open questions 3 to 5, 8, 9 re-cited |
| Tests | no new tests in `cmd/pibot`; names unchanged | 7: new manual check 12, JS test gaps extended |
| Open questions | none resolved | added 10 to 14 (live group author, unused `author` argument, settings form refill, dead CSS rule, image volume) |

## Review of drift update

Fresh-eyes check of the evening drift against `cmd/pibot/main.go`, `frontend/{app.js,settings.html,settings.js,style.css}`. `CGO_ENABLED=1 go test ./cmd/pibot/` and the other three packages pass; `cmd/pibot` has only `TestEndpointPrecedence` and `TestGroupAgentsSortsGroupsAndNames`, as the spec says. No em-dashes, token values or backup content found.

| id | severity | claim | evidence | resolution |
|---|---|---|---|---|
| R1 | low | Open question 4 still cited `app.js:1050-1051` for `logUI` calls; those lines are now `scheduleCard`. The start-up logging is at `app.js:1162-1163`. | `app.js:1049-1052`, `1162-1163`. | Fixed in design.md. |
| R2 | low | Manual check 10 listed the tray items without `Agent computer…`. | `main.go:312`; 3.19 item 10. | Fixed in design.md. |
| R3 | none | Group label rules (`Working… · n step(s)` only when live and a card is running, else `Used n tool(s)`, ` · k failed`, three names plus ` +n`). | `app.js:769-780`. | Verified. |
| R4 | none | Stored vs live grouping, text and screenshot end a group, live groups carry no author. | `app.js:737-755, 973-1003`; `toolEvents` sets no author. | Verified. |
| R5 | none | `shotPreview`, `openLightbox`: formats, 360 px cap, tooltip and alt text, Escape in capture phase, 80 px margin. | `app.js:782-812`, `style.css:476-487`. | Verified. |
| R6 | none | Library thumbnails 56 x 36, tooltip, caption, fallback row. | `app.js:607-618`, `style.css:488`. | Verified. |
| R7 | none | Window sizes (Settings 580 x 740 min 460 x 420; Agent computer 1296 x 860 min 640 x 440), agent-computer close drops reference, falls back to Settings without token. | `main.go:123-125, 138-168`. | Verified. |
| R8 | none | Tray item before `Settings…`; settings form, `settings.js` cites, `open-agent-computer` event, call tables. | `main.go:312-313`; `settings.html:28-44`; `settings.js:19-26, 73-97`. | Verified. |
| R9 | none | New open questions 10 to 14 are real. 10: `app.js:988` vs `746`. 11: unused `author` (`app.js:786`). 12: `show(view)` refills endpoint field. 13: `.tool-msg` only in `style.css:345`. 14: cross-reference to 003 Q10 and 005, not a duplicate (webview side). | Code as cited. | Verified. |
| R10 | low | Agent computer content is in 007; 006 lists only touch points. | `design.md` 3.1, 3.13, 3.17, 3.19. | Verified, links only. |

Counts: high 0, med 0, low 2 (both fixed), verified 8 (one of them a low-severity scope note, left as is).


## Code review 2026-11-15

Fresh-eyes review of the code (Go, frontend, spec drift). Severity is the reviewer's; resolution is what changed.

| # | Severity | Finding | Resolution |
|---|---|---|---|
| C1 | high | Switching chat or agent while a reply streamed detached the turn's working node; the next event threw in `insertBefore`, `done` was never handled and the composer stayed locked. A `Send` resolving after an agent switch wrote the new session id into the other agent. | Fixed: events for a turn whose transcript is no longer shown are not drawn but still end the turn; the new session is stored only if the same agent and chat are still open. |
| C2 | medium | Agent Markdown images load remote URLs automatically and the webview has no CSP, so a prompt-injected reply can leak data by URL. | Open, needs a decision: a CSP (`img-src 'self' data:`) or rendering remote images as links changes what replies show, so it needs a spec. |
| C3 | low | The screen pane kept its stream after Settings changed the URL or token. | Fixed: the `settings` handler closes it. |
| C4 | low | A resumed schedule showed no next run until the panel reloaded (fixed, 100 R1); Settings `show()` wipes unsaved input in the other form; `new URL(st.url)` is unguarded. | Fixed: all three (the toggle reloads the panel; `show(view, form)` refills only the saved form; `hostOf` guards `new URL`). |
| D1 | — | Body still described the removed Schedules view, old agent-computer window and missing avatars/screen pane (drift from 100, 102, 103). | Fixed: body rewritten for the code as of 2026-11-15. |
