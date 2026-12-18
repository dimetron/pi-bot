# 116 · Markdown file preview in chat

Status: Implemented
Updated: 2026-11-16
Code: `cmd/pibot/frontend/app.js`, `cmd/pibot/frontend/style.css`, `internal/chat` (file parts), `internal/desktop` (save), `cmd/pibot/main.go` (save dialog)

## 1. Context and problem

Agents write Markdown files: reports, plans, `open-items.md`, lesson pages. In the chat they show up only as a tool card whose Arguments block holds the file as escaped JSON (`Write`, `write_file`, `create_or_update_file`), or as an A2A file part that the transcript doesn't show at all. Reading one means expanding the card and reading raw JSON. There is no way to copy the file as Markdown or save it.

User request, 2026-11-16: "allow preview MD files from files in Chat", "with copy / download small icons".

## 2. Goals and non-goals

Goals:
- A Markdown file whose full content is in the chat shows as a file chip, and one click opens a rendered preview.
- The chip and the preview have small **Copy** (the Markdown source) and **Download** (save as a `.md` file) icons.

Non-goals:
- Reading files from the agent's sandbox. kagent has no workspace-file API (spec 100 Library note), so a path the agent only *mentioned*, or a file changed with `Edit`, has no content to preview. Those stay as they are.
- Fetching `http(s)` file-part URLs. They keep opening in the browser.
- Editing files, or previewing other formats (code, CSV, PDF).
- The Library tab (agent panel). Its file rows keep opening the chat; the chip in that chat then previews.

## 3. User-visible behaviour

**Where a chip appears.** In the transcript, live and from history:
1. A tool call named `Write`, `write_file` or `create_or_update_file` whose path argument (`file_path`, `path`) ends in `.md` or `.markdown` and whose arguments include `content` as a string. The chip is its own transcript row right after the tool-call group (as screenshots are), so it is visible without expanding anything; later calls start a new group.
2. An agent message with a file part whose media type is `text/markdown` (or `text/plain` with a `.md`/`.markdown` name) and inline bytes. The chip sits under the bubble. Live stream events don't carry file parts, so these chips appear when the chat is loaded from history (reopened), not while the reply streams.

**The chip:** `▤ report.md · 4.2 KB` and two icon buttons, ⧉ Copy and ⤓ Download (14 px, muted, hover shows a tooltip; same look as the message Copy action). Clicking the name opens the preview.

**The preview:** a pane over the chat (like the image lightbox but a sheet, max 860 px wide, scrolls), with a header: file name, the path in muted text, and the same ⧉ Copy, ⤓ Download, plus a Source toggle (rendered ↔ raw text) and × close. Esc closes. Content is rendered the way replies are: GFM through `Service.Markdown` (raw HTML escaped), Mermaid blocks drawn with the same toolbar, links open in the browser.

**Copy** puts the Markdown source on the clipboard and shows "Copied" for a second, as the message Copy does.

**Download** opens the macOS save dialog (Windows/Linux: their native one) with the file's base name prefilled, and writes the source as UTF-8. Cancel does nothing. A write error shows a red toast.

Several Writes of the same path in one chat each get their own chip; each previews the content of that write.

## 4. Design

**Frontend (`app.js`):**
- `markdownFile(tool)`: parses `tool.args`, returns `{name, path, text}` when the rules in §3.1 hold, else null. Called from `toolCard` and when a live tool update arrives (args can arrive before the result; the chip shows once args are complete).
- `fileChip(file)`: the chip element. `openPreview(file)`: the sheet; renders with `api("Markdown", text)` and runs the existing diagram pass on the result.
- File parts: `m.files[]` entries with a `text` field (below) get a chip under the bubble.
- Download calls `api("SaveTextFile", name, text)`.

**Go:**
- `internal/chat.File` gains `Text string \`json:"text,omitempty"\``, filled for `Part_Raw` parts that are Markdown (media type or name as in §3.2) and valid UTF-8, up to **256 KiB**; larger ones keep only `Size`. Other raw parts are unchanged.
- `desktop.Service.SaveTextFile(name, text string) (string, error)`: asks `SettingsConfig.SaveDialog(name)` for a path (empty = cancelled), writes with 0644, returns the path. The name is reduced to `path.Base` and must end in `.md`/`.markdown` (else `.md` is appended) so an agent-chosen name can't steer the dialog elsewhere. `cmd/pibot/main.go` supplies `SaveDialog` with Wails' `Dialog.SaveFile()`; `internal/desktop` stays free of UI code.
- Session logs (spec 111) are unchanged: tool args are already logged; file text is not added there.

**Sizes.** Tool args are already in memory and in the transcript cache (spec 115); the preview doesn't add a copy beyond the rendered HTML while it is open.

**Failure modes.** Malformed args JSON → no chip. Markdown render error → the sheet shows the source as text. Save dialog unavailable (no window) → error toast.

## 5. Security and privacy

- Agent Markdown is untrusted: rendered by goldmark with raw HTML omitted, as replies are; Mermaid in `strict` mode.
- The save dialog is the only way a file reaches disk, and the user picks the location. Nothing is written without that dialog.
- No new network calls, no secrets involved.

## 6. Test plan

- `internal/chat`: raw markdown part ≤ 256 KiB gets `Text`; > 256 KiB, invalid UTF-8 and non-markdown parts don't.
- `internal/desktop`: `SaveTextFile` with a fake dialog: writes the content, returns the path; cancelled → no file, no error; name `../../x` → base `x.md`.
- Frontend, in the browser preview with the stub runtime: a history containing a `Write` of `notes.md` shows the chip; the preview renders headings, a table and a Mermaid block; Copy and Download call the right methods; Esc closes; `Edit` of a `.md` and a `Write` of `main.go` show no chip.
- Manual in the rebuilt app: a claude chat that writes a `.md`; Download saves it.

## 7. Rollout and rollback

App-only; no cluster change. Rollback is reverting the commit.

## 8. As built (2026-11-16)

- Matches §3–§5, with the two placements noted in §3 (chip row after the group; file-part chips from history only).
- Save dialog: `desktop.SetSaveDialog` (a package function, so Wails doesn't bind it), wired in `cmd/pibot/main.go` to `app.Dialog.SaveFile()` attached to the main window.
- `chat.IsMarkdown` decides by media type `text/markdown`, or a `.md`/`.markdown` name with no type, `text/plain` or `application/octet-stream`.
- Checked in the browser preview with a stub runtime and real goldmark: chips for a `Write` of a `.md` and a Markdown file part; none for `Edit`, a `.go` Write or a PNG part; the preview drew a table and a Mermaid diagram and dropped a `<script>`; Source, Download (toast "Saved …") and Esc worked. Manual check in the rebuilt app pending.

## 9. Open questions

- Should `Edit` / `MultiEdit` on a `.md` file get a chip that previews only the `new_string` fragment? Proposed: no (a fragment reads as the whole file).
- Should the same preview apply to other text files (`.txt`, `.yaml`, code) as plain text? Proposed: later, if wanted.
