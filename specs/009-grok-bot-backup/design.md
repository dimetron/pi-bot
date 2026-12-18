# 009 Grok Bot backup exporter (`scripts/grok-bot-backup`)

Status: Implemented
Updated: 2026-11-15
Covers: [`scripts/grok-bot-backup/main.go`](../../scripts/grok-bot-backup/main.go), [`pyjson.go`](../../scripts/grok-bot-backup/pyjson.go), [`main_test.go`](../../scripts/grok-bot-backup/main_test.go)

This is an as-built spec. It describes what the code does on 2026-11-15, written from the code. It contains no backup or transcript content (AGENTS.md section 2): only file layouts, field names and formats. Related: AGENTS.md sections 2 and 3 (backup rules, Go-only policy).

## 1. Context and problem

The agent team started as Grok Bot agents. The Grok Bot desktop client keeps a local cache of each bot (description, settings, the most recent transcript entries, composer drafts, sidebar layout, cloud-agent info) in a directory of base32-named `.blob` JSON files. Before the move to kagent, that cache was exported into a readable, diffable folder, `backup/grok-bot-2026-11-14/`, which is the read-only input to the roster reconstruction (AGENTS.md section 2).

The first exporter was a Python one-off. Section 3 of AGENTS.md forbids Python in this repo, so it was ported to Go. The port had to produce the same files byte for byte, so the existing backup stayed valid and a later re-export can be compared with it. That requirement drives the Python-compatible JSON encoding in `pyjson.go`.

## 2. Goals and non-goals

Goals (as built):

- Read the Grok Bot client cache and write one folder per bot with Markdown views (description and settings, one file per conversation thread, an attachment manifest) plus raw JSON.
- Write shared data (`_shared/`) and a raw copy of the persistence store and attachment image cache.
- Produce the same bytes as the Python exporter for the same input, including JSON key order and number and string formatting.
- Standard library only (AGENTS.md section 3 dependency budget).

Non-goals (not in the code):

- No network access. It does not talk to Grok's servers, so it cannot fetch the full system prompts, memory, automations or attachment files, which live server-side. It exports only what the local cache holds.
- No import into kagent and no parsing of prompts or schedules. Reconstruction from the export is manual (AGENTS.md section 2).
- No redaction. The output is a faithful copy of personal data.
- No incremental or merge-aware backup, no encryption, no non-macOS source path.

## 3. User-visible behaviour

There is no UI. The behaviour is a CLI.

- Command: `go run ./scripts/grok-bot-backup <out-dir>`. Exactly one argument; any other count prints `usage: go run ./scripts/grok-bot-backup <out-dir>` and exits non-zero. There are no flags.
- Source: fixed at `~/Library/Application Support/Grok Bot` (macOS). The persistence store is its `sand-client-persistence` subdirectory and the image cache is `attachment-image-cache`.
- Output on stdout: one tab-separated line per bot, `name<TAB>entries<TAB>threads<TAB>files`, in the order of the summary table. Errors go to stderr through `log.Fatal` with no timestamp, and the exit status is non-zero.
- The Grok Bot app does not have to be closed; the exporter only reads. Reading a store being written could give a partial file and an error (not guarded).

### 3.1 Output layout (per AGENTS.md section 2)

```text
<out-dir>/
  README.md                      # summary table, source path, generation time
  <Bot>/                         # one per roster row, name made file-safe
    system-prompt.md             # description, settings table, automations seen, unsent draft
    sessions/<date>_thread-<id>.md
    files.md                     # attachment manifest (references only)
    raw/bot.json
    raw/transcript.json          # only when the bot has a transcript
  _shared/
    cloud-agents.json
    sidebar.json
    attachment-image-cache/      # raw copy
    raw-sand-client-persistence/ # raw copy of every blob
```

- A bot folder name is the bot name with the characters `/ \ : * ? " < > |` and control characters replaced by `_`, then trimmed of spaces and dots; an empty result becomes `unnamed`. If two bots map to the same name, the later one gets ` (<first 8 characters of its id>)` appended.
- Bots are processed in case-insensitive name order (stable).
- `system-prompt.md`: the bot name as title; the cached description (`_(empty)_` when empty) and a note that only the description is cached locally; a Settings table (id, title, avatar shape and colour, voice id, speed and language, harness, origin, visibility, isGroup, notification flags, created and last activity times, pinned, sidebar section); an "Automations seen in transcript" list (name and id from `event` entries that carry an automation id); an "Unsent composer draft" block when one exists.
- `sessions/`: one Markdown file per thread, named `<first entry date>_thread-<thread id>.md`. A thread id comes from the entry id prefix `t<digits>` or `tb`; other entries go to `misc`. Threads are in first-seen order. Entries are sorted by sequence number, then timestamp. Each entry is a `###` heading (speaker, local time, entry id) followed by its body.
- Entry kinds rendered: message, user attachment, bot messages of type text, attachment, widget, cursor-agent (with cloud-agent PR info), credential request, secret request (value never stored locally), connector; event; voice call; MCP app (arguments re-indented as JSON). Anything unknown is dumped as a JSON block.
- `files.md`: a table of attachments with time, thread, name, size and the remote path. The files themselves are on the bot's remote box.
- Times are formatted in the local time zone as `YYYY-MM-DD HH:MM:SS`; a missing or zero time is `?`. The README's generation time is local too. Output therefore depends on the machine's time zone (see open questions).

## 4. Design

### 4.1 Data flow (`main.go`)

1. `loadStore` decodes every `*.blob` in `sand-client-persistence`. The file name is the base32 (RFC 4648, lower case, padding stripped) encoding of a dot-separated key, decoded by `decodeKey`; each blob is a JSON object whose `value` field is kept. A repeated key keeps its first position and its last value.
2. `run` looks up four required blobs by key suffix: `roster.last-roster`, `cloud-agents.infos`, `ui-agent-refs`, `sidebar.last-sections`. A missing one is an error (`no blob with suffix ...`). Transcripts (`.transcript.replicas.<bot id>`) and composer drafts (`.composer-drafts.<bot id>`) are indexed by the last key segment.
3. For each roster row it writes the bot folder (section 3.1), then `_shared/`, the two raw copies and `README.md`.
4. `copyTree` copies a directory into the destination, merging into existing directories, keeping file modes and modification times. Directories are created 0755 and files 0644 in the new output (mode of the source is kept for the raw copies).

### 4.2 Python-compatible JSON (`pyjson.go`)

The Python exporter used `json.load` and `json.dumps(indent=2)`. To match it:

- `object` keeps key order (Go maps do not), and `decodeJSON` builds it with `json.Decoder` and `UseNumber`, so numbers keep their literal form. It reads exactly one value and rejects trailing data.
- `pyNum` renders integers as written (big integers through `math/big`) and floats the way Python does (`pyFloat`: shortest round-trip digits, fixed notation for 1e-4 <= |f| < 1e16, otherwise an exponent such as `1e-05` or `2.5e+16`, and `1.0` for a whole float).
- `pyJSON(v, ascii)` is `json.dumps(v, indent=2, ensure_ascii=ascii)`: two-space indent, `,` and `: ` separators, empty `[]` and `{}` on one line, the escapes `\" \\ \n \r \t \b \f`, other control characters as `\u00xx`. With `ascii` true (used only for `sidebar.json`), every character outside space to `~` is written as `\uXXXX`, with a surrogate pair above U+FFFF; otherwise non-ASCII text is written as is.
- Python semantics for the Markdown text are copied by helpers: `get` and `getOr` (`dict.get`, null is not absent), `truthy` (`bool(v)`), `number` (`v or 0`), `pyStr` (`str(v)`: `None`, `True`, `False`, numbers as above), `title` (`str.title()`), `pyFixed0` (`f"{x:.0f}"`, round half to even), `orEmpty` (`x or ''`).

### 4.3 Failure modes

| Case | Result |
|---|---|
| Wrong argument count | usage message, exit non-zero |
| Source directory missing or unreadable | error, nothing written |
| A blob name is not valid base32, or a blob is not one JSON value | error naming the file, run stops |
| A required blob is missing | error `no blob with suffix ...`, run stops |
| `attachment-image-cache` missing | `copyTree` returns the walk error and the run stops after the bot folders and shared JSON were written (inferred from the code; not exercised in tests) |
| Output directory already has content | files are overwritten and stale files from an earlier run are left in place (no cleanup) |
| Unsupported value type reaches `pyJSON` | panic (cannot happen for decoded JSON) |

## 5. Security and privacy

- The output is personal data: private mail, calendar, finance and travel details live in the transcripts, and the raw copies include every persisted blob. Never commit it, never push it, never paste it into issues, PRs or third-party prompts. `backup/` is listed in `.gitignore`, and `.dockerignore` is an allow-list that leaves it out (AGENTS.md section 2).
- The exporter holds no secrets and reads no environment variables. Secret-request entries record only a label and the target name; their values are not stored locally by Grok Bot.
- Output permissions are 0755 for directories and 0644 for the files the exporter writes itself (the raw copies keep the source's modes), so on a shared machine the export is readable by other users. Create `<out-dir>` under a private directory (see open questions).
- This spec and the tests use invented values only.

## 6. Test plan

`main_test.go` (stdlib `testing`, no fixtures from the real backup):

- `TestDecodeKey`: base32 key decoding without padding.
- `TestSafe`: file-name sanitising, including the `unnamed` fallback.
- `TestThreadOf`: thread id extraction (`t<digits>`, `tb`, none).
- `TestPyJSONKeepsOrderAndPythonFormat`: key order, `1.0`, `100000.0`, `1e-05`, `2.5e+16`, empty containers, control-character and quote escapes, and the `ensure_ascii` form including a surrogate pair.
- `TestDecodeJSONRejectsExtraData`: one value only.
- `TestPyStr`: `None`, `True`, number normalisation, `str.title()`.
- `TestRenderMCPAppArgs`: tool arguments are re-indented as JSON.

What proves it works: the Go export of the real cache was compared with the Python exporter's output on 2026-11-14 and found byte-identical (AGENTS.md section 2). That comparison is not automated and cannot be repeated now, because the Python original is not in the repo. Gaps: no end-to-end test of `run` on a synthetic store, no test of `copyTree`, and the entry renderer is covered for one kind only.

Run: `go test ./scripts/grok-bot-backup/`.

## 7. Rollout and rollback

Nothing is deployed and the cluster is not touched. The tool is run by hand on the Mac that holds the Grok Bot cache. It only writes under `<out-dir>`; delete that directory to roll back. The reference export is `backup/grok-bot-2026-11-14/`, which stays read-only (AGENTS.md section 2); write new exports to a new directory and compare.

## 8. Open questions

1. The source path is hard-coded to the macOS location. Should it be a flag or environment variable, now that Grok Bot is being retired and the cache may be moved?
2. Output modes are world-readable (0755 and 0644) for personal data. Should new files be 0600 and directories 0700?
3. Times use the machine's local zone, so a re-export on a machine in another zone differs from the reference one. Should they be written in UTC or with an explicit offset? Changing it breaks the byte-identical guarantee, so it would need a new version of the layout.
4. A missing `attachment-image-cache` stops the run. Is the cache always present, or should a missing directory be skipped?
5. The byte-identical claim cannot be re-verified without the Python original. Keep the 2026-11-14 comparison as the only evidence, or add a small golden-file test built from invented data?
6. The output directory is not cleaned, so an export into an old directory can mix runs. Should the tool refuse a non-empty `<out-dir>`?
