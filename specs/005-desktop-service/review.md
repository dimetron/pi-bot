# Review of 005 Desktop service

Reviewer: fresh-eyes audit against `internal/desktop/`, `internal/settings/`, `internal/cronphrase/` and `cmd/pibot/main.go`, 2026-11-14. `go test ./internal/desktop/ ./internal/settings/ ./internal/cronphrase/` passes. Raw-HTML and `net/url` behavior was confirmed with a throwaway Go program in the scratchpad (goldmark v1.8.7).

Checked and found correct: bound method list and signatures, timeouts (30 s, 30 min, 1 min, 15 s), event names and ordering rules, frontend handler lines (`app.js:866, 1030, 1034, 1059, 399`), `stabilize` regex and examples, hold-back and de-dup, move-to-group emit, panel limits (10 per schedule, 20 total, 15 chats, 4 concurrent), write-tool list and argument keys, Library regexes, settings path, schema, modes and precedence, NormalizeURL rules, cronphrase rules and all test names. Header (Status, Updated, Covers) and the section order follow AGENTS.md 9.3 (failure modes sit in their own section 6 instead of inside Design; accepted). No em-dashes, no `backup/` content.

| ID | Severity | Claim | Evidence | Resolution |
|---|---|---|---|---|
| R1 | high | "Extra `delta` flushes at a terminal event come out in the order the parts first arrived", and `finish()` "for each part in arrival order" returns them in that order. | `internal/desktop/stream.go:61-69` returns a `map[string]string`; `internal/desktop/desktop.go:284` ranges over it, so the order is random for more than one part. | Fixed in design.md (4.3, 4.5, 4.10) and added to Open questions. |
| R2 | med | Section 6: "Settings path unavailable: `Settings` returns empty fields. `TestEndpoint` returns `settings are not available`." | `internal/desktop/settings.go:45-49` still returns `kagentUrl`; `TestEndpoint` tests `Dial == nil`, not `Path` (`settings.go:60`); `main` configures both together (`cmd/pibot/main.go:84-89`). | Fixed in design.md (4.8 Settings, section 6). |
| R3 | med | 4.7: dangerous URL schemes "neutralized", HTML "omitted", unverified. | Throwaway run: `<script>` gives `<!-- raw HTML omitted -->`; inline tags are replaced and inner text kept; `javascript:` href becomes `""`; `data:image/png` image sources are kept; table cell HTML omitted too. | Fixed in design.md (4.7), now stated as confirmed. Still no repo test (listed under Gaps). |
| R4 | med | NormalizeURL table implies a scheme-less value gets the scheme error. | `url.Parse("127.0.0.1:18083")` fails (first error text); `localhost:8080` parses with scheme `localhost`; `https://h?` passes and keeps the `?` (`internal/settings/settings.go:64-80`). | Fixed in design.md (4.8). Code left alone (as-built). |
| R5 | med | 4.6 upcoming sort "earlier nextRun first" omitted what a missing next run does. | `internal/desktop/panel.go:67-76` with `kagent/schedule.go:51-53` (zero time when unset): zero sorts before every real time. | Fixed in design.md (4.6). |
| R6 | low | AgentPanel error returns "an empty Panel". | `panel.go:55` returns `Panel{}` whose slices are nil (JSON null), not `[]`; the call is rejected anyway. | Fixed in design.md (4.6). |
| R7 | low | Status says `user` is `""` on failure. | `desktop.go:95-99` sets `User` to whatever the client returned; real client returns `""` (`kagent.go`). Same in `TestEndpoint` (`settings.go:66-70`). | Fixed in design.md (4.2). |
| R8 | low | Path pattern text: "preceded by ... `( [` a backtick" was ambiguous; trailing `\b` and the no-extension case were missing. | `panel.go:183`. | Fixed in design.md (4.6). |
| R9 | low | `Save`: "creates the directory with mode 0700". | `internal/settings/settings.go:47`: `MkdirAll` applies 0700 only to directories it creates, subject to umask. | Fixed in design.md (4.8). |
| R10 | low | cronphrase: "the twelve cases in section 4.9" but only ten are shown. | `internal/cronphrase/cronphrase_test.go:8-19` also has `0 8 * * 1` and `0 18 * * 0`. Repeated entries (`1,1`) and the raw form keeping interior whitespace were undocumented (`cronphrase.go:17,65-72`). | Fixed in design.md (4.9). |
| R11 | low | Section 4.1: "a nil watcher panics (inferred)". | `internal/watch/watch.go:136-164` take `w.mu.Lock()` on a nil pointer, so it does panic. Statement is right; no change needed. | Left as is (accurate). |
| R12 | low | Open question 3: "`docs/DESIGN.md:172` says Library loads only when the tab opens; not checked". | Line exists (`docs/DESIGN.md:172`). The frontend half is outside this spec's scope (spec 006). | resolved by the orchestrator: verified in `app.js:415` and `app.js:444`; open question 3 updated |
| R13 | low | Open questions 1 to 6. | Each cited line was checked: `desktop.go:205`, `AGENTS.md:46`, `docs/DESIGN.md:54`, `docs/ARCHITECTURE.md:48,64,99,298`, `panel.go:104`, `kagent.go:197-204`, `stream.go:24-31`, `main.go:316-332`, `settings.go:24,86` all say what the spec claims. None duplicates another. Q2 is a doc-wording note, not a disagreement. | Left for author: consider moving Q2 to the behavior list. |
| R14 | low | Test-plan gaps list. | Verified that none of the listed gaps has a test in `desktop_test.go`, `panel_test.go`, `settings_test.go`. | Left as is (accurate). |

## Drift update 2026-11-14 (evening)

Scope: `design.md` re-read against `internal/desktop/{panel,settings}.go` and their tests, `internal/settings/settings.go`, and `cmd/pibot/main.go` and `app.js` for the cited lines. `desktop.go` and `stream.go` were not changed and their citations still hold. No code was changed.

| Area | What changed in code | What changed in the spec |
|---|---|---|
| Settings file | `Settings` gained `AgentComputerURL` and `AgentComputerToken` and `DefaultAgentComputerURL` (`settings.go:16-26`) | 4.8 schema and `Load`/`Save` text list three keys; 7 says the file now holds the agent computer token in plain text; 9 rollback notes an older build drops the new keys on save |
| `SettingsView` | two new fields `agentComputerUrl`, `agentComputerTokenSet`, read from the file on every `Settings()` call (`settings.go:39-59`) | 4.8 `Settings()` bullet; failure-modes row for an unreadable file |
| `SaveSettings` | loads the file first, keeps the other keys, returns a load error (`settings.go:151-160`) | 4.8 step 3; failure modes; new open question |
| New bound methods | `SaveAgentComputer`, `AgentComputerLink` (`settings.go:68-109`) | one-line rows in 4.2 and a boundary line in 5, linking to 007 (not described in depth) |
| Library | tool images become `media` items with a data URL `image`, a private de-dup `id`, and a cap of 30 images (`panel.go:129-135, 184-192, 222-227`) | 3, 4.6 item shape, duplicate key, image cap, extraction table row; test and gap lists; new open question |
| Message shape | `chat.Tool` has `server` and `images` | 4.2 note on `Rendered` |
| Frontend citations | event handlers moved to `app.js:966, 1146, 1171`; there is no `agents` handler | 4.10 rewritten to say so |
| Other citations | `pathRe` at `panel.go:199`, `Computer` comment at `panel.go:105`, `NormalizeURL` call at `settings.go:146`, `Source` comment at `settings.go:26`, `endpoint()` at `main.go:352-368` | open questions 2, 3, 5, 6 re-cited |
| Tests | new `TestAgentComputerSettings`; `TestLibraryCollectsLinksAndFiles` checks screenshots; `TestSaveSettingsSwitchesEndpoint` checks only that `kagentUrl` is cleared | section 8 lists and gaps updated |
| Open questions | none resolved | added: no total byte cap on Library images; `SaveSettings` fails on an unparsable file; `Settings()` hides a load error |

## Review of drift update

Fresh-eyes check of the evening drift against `internal/desktop/{settings,panel}.go`, `internal/settings/settings.go`, `cmd/pibot/main.go` and `app.js`. Tests in the four packages pass. No em-dashes, token values (the test value is not repeated in the spec) or backup content found.

| id | severity | claim | evidence | resolution |
|---|---|---|---|---|
| R1 | low | Extraction table lists tool images before file parts, but the code processes file parts first, then tool images, then write-tool paths. The order matters for equal timestamps because the sort is stable. | `panel.go:215-227`. | Fixed in design.md: image row moved after the file-part row. |
| R2 | none | `Settings()` view fields, load error ignored, default URL and `false` with no path. | `settings.go:39-59`. | Verified. |
| R3 | none | `SaveSettings` loads first, keeps agent computer keys, returns the load error, changes nothing then. | `settings.go:151-160`; failure-mode row 361 consistent. | Verified. |
| R4 | none | Library `image` data URL, private `id`, duplicate key, cap of 30 applied after the time sort. | `panel.go:129-135, 176, 184-192, 222-227`. | Verified. |
| R5 | none | Event handlers at `app.js:966, 1146, 1171`; no `agents` handler; tray handler `main.go:175`. | `app.js` lines match; `main.go:175`; section 4.10 also leaves out other frontend handlers (`alert`, `open-*`), and the next paragraph covers them. | Verified. |
| R6 | none | Citations `panel.go:105, 199`, `settings.go:26, 146`, `main.go:352-368`, `main.go:143-148`, `app.js:399, 415, 444`. | All match current code. | Verified. |
| R7 | none | Tests: `TestAgentComputerSettings`, `TestLibraryCollectsLinksAndFiles` (two screenshots), `TestSaveSettingsSwitchesEndpoint` (reset clears `kagentUrl`). | `desktop_test.go:211, 249`; `panel_test.go:86`. | Verified. |
| R8 | none | Three new open questions (no total image byte cap, `SaveSettings` fails on unparsable file, `Settings()` hides load error) are real and distinct from each other and from 003 Q10 (per transcript vs per Library call). | Code as above. | Verified. |
| R9 | low | Agent computer detail stays in 007; 005 only has two rows, a boundary line and security text. | `design.md` lines 95-96, 346, 367. | Verified, links only. |

Counts: high 0, med 0, low 1 (fixed), verified 8 (one of them a low-severity scope note, left as is).


## Code review 2026-11-15

Fresh-eyes review of the code (Go, frontend, spec drift). Severity is the reviewer's; resolution is what changed.

| # | Severity | Finding | Resolution |
|---|---|---|---|
| C1 | medium | `AgentComputerLink` was an exported Service method, so Wails bound it and any frontend code could read the agent computer token from the link fragment. | Fixed: it is a package function `desktop.AgentComputerLink(svc)`; ↗ emits `browser-agent-computer` and Go opens the browser; Settings checks `agentComputerTokenSet`. |
| C2 | low-medium | Library file-part URLs (agent-controlled, any scheme) reached `Browser.OpenURL`. | Fixed: only `http(s)` kept in Go, checked again in the click handler (`TestLibraryCollectsLinksAndFiles`). |
| C3 | medium | `KAGENT_TOKEN` goes to any URL typed into Settings' Test; `http://` endpoints are accepted, also for the agent computer token. | Fixed for `KAGENT_TOKEN`: `kagent.NewScoped` sends it only to the startup and default hosts, also after `SetURL`. Open: `http://` endpoints are still accepted (the tailnet encrypts them). |
| C4 | low | settings.json: a stale `.tmp` keeps wider permissions, no fsync, unlocked load-modify-save from two windows. | Fixed: `CreateTemp` + fsync + rename, directory set to 0700, `saveMu` serialises saves (`TestSaveTightensModes`). |
| C5 | low | `SetGroup` can leave Agent and template with different groups when the second write fails; empty session titles are cached forever. | Titles: fixed, an empty title is not cached. `SetGroup` ordering: open (either order can leave a half-moved agent; `pibot-sync` reports it). |
