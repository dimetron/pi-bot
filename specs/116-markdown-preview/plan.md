# 116 · Markdown file preview in chat: plan

1. `internal/chat`: `File.Text` for inline Markdown parts ≤ 256 KiB, valid UTF-8; `IsMarkdown`. Test: `TestFilesMarkdownText`.
2. `internal/desktop`: `SaveTextFile` + `SetSaveDialog`, name reduced to a `.md` base. Tests: `savefile_test.go`.
3. `cmd/pibot/main.go`: wire Wails' save dialog to the main window.
4. Frontend: `markdownFile`, `fileChip`, `fileNode`, `openPreview`; hooks in `transcriptNodes`, the live tool handler and `messageNode`; Download icon; CSS.
5. Verify: `make test`; browser preview with a stub runtime (chips, preview, Source, Download, Esc); manual check in the rebuilt app.
6. Docs: design as-built, `specs/README.md`, AGENTS.md §8.
