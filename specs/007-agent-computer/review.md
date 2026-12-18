# Review of 007 Agent computer

Reviewed: 2026-11-14. Scope: `design.md` against the files it covers and `tmp/mcp-desktop-demo` (README "Deploy to kagent", `deploy/`, `desktop-gw/`). No cluster contact. `CGO_ENABLED=1 go test ./internal/settings/ ./internal/desktop/` passes. No token value appears in the spec. No em-dashes. `backup/` not read.

Checked and correct: defaults and JSON keys, URL format, file modes 0600/0700 and the temp-file rename, `Bearer ` stripping, link format, window options (name, title, 1296x860, min 640x440, RGB 17,17,17), event names and emitters, tray order, card condition and location, toast and button texts, Ingress and EgressPolicy fields and line ranges, roster tool name and lines, test name and line, external contract (ports, routes, `requireToken` coverage, 60 s ticket TTL, headers, Secret keys, rotation steps). Header, section order and open-question line references are in order, except as listed.

| id | severity | claim | evidence | resolution |
|---|---|---|---|---|
| F1 | med | Section 5: with an unknown settings path, `AgentComputerLink` fails with `open : no such file or directory`. | `internal/settings/settings.go:41-43`: `Load` treats a not-exist error as a missing file and returns no error. `os.ReadFile("")` is a not-exist error. The real result is the no-token message. | fixed in design.md |
| F2 | low | Section 5: "Settings file unreadable or invalid JSON" returns `settings <path>: <error>`. | `settings.go:44-49`: only the JSON error is wrapped; a read error is returned raw. | fixed in design.md |
| F3 | low | Open question 11 cites `internal/settings` lines 78-98 for `NormalizeURL`; the file has 89 lines. | `internal/settings/settings.go:71-89` | fixed in design.md |
| F4 | low | Test gaps list "only `Bearer `" without saying what happens. | `internal/desktop/settings.go:86-87`: `TrimSpace` runs before `TrimPrefix`, so `Bearer` (no trailing space) is stored as the token. | fixed in design.md (the gap entry now states the behaviour) |
| F5 | low | Section 4.2 gives roster egress lines "near 937 and 957". | `deploy/roster.yaml:938` (claude), `:957` (codex) | left for author: "near" is hedged and harmless |
| F6 | low | Test infrastructure: `chat_test.go` lines 203-236 mention `mcp-desktop` tool names; section 7 says no test names it in roster tests only, which is true, but the chat tests are not mentioned. | `internal/chat/chat_test.go:203,224,235` | left for author: belongs to the screenshot-preview spec (section 4.7) |
| F7 | low | Re-implementation gap: the spec does not say that `settings.js` `show()` re-fills the URL field with the default when none is saved, and that clearing the URL field and saving restores the default. | `settings.js:18-22`, `desktop/settings.go:77` | left for author: derivable from section 4.4, minor |
| F8 | low | Section 3 and 5 do not state that the Settings URL input is `type="url"` and the form has `novalidate`, so validation is Go-only. | `settings.html:28,33` | left for author: minor |
| F9 | low | "67 tools" is taken from `docs/TOOLS.md`; not verified in `desktop-gw` (`tools.go` has no countable list, the tools come from the MCP backends). | `docs/TOOLS.md:253` | resolved by the orchestrator: on deploy (2026-11-14) RemoteMCPServer `mcp-desktop` reported "Discovered 67 MCP tools", and the desktop-gw log showed `tools/list tools=66` from cua-driver; the 67th is presumably `desktop_view`. Count confirmed for cua-driver 0.38.0 |

Open questions: all 15 refer to real code or doc lines (checked: `docs/TOOLS.md:262`, `roster.yaml:942,961`, ingress comment lines 6-7, `main.go:138-168`, `app.js:543-550`, `settings.html:30`, `main.go:312`, `settings.go:55,70-93,86-88,108`). No duplicates. Questions 6 and 12 are design choices, not drift, and are labelled as questions.

Counts: high 0, med 1, low 8. Fixed 4 (F1 to F4), left 5 (F5 to F9).


## Code review 2026-11-15

Fresh-eyes review of the code (Go, frontend, spec drift). Severity is the reviewer's; resolution is what changed.

| # | Severity | Finding | Resolution |
|---|---|---|---|
| C1 | medium | The token reached the webview through the bound `AgentComputerLink`, contradicting "the token never reaches JavaScript". | Fixed (see 005 C1). The ↗ path still puts the token in the system browser's history. |
