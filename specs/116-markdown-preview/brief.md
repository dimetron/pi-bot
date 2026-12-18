# 116 · Markdown file preview in chat: brief

Updated: 2026-11-16

**Problem.** Markdown files agents write appear only as JSON inside a collapsed tool card, or not at all (inline file parts). They can't be read comfortably, copied as Markdown or saved.

**Request (2026-11-16):** "allow preview MD files from files in Chat", "with copy / download small icons".

**Options considered.**
1. Preview only content already in the chat (Write-family tool arguments, inline file parts). No new API. **Chosen.**
2. Read files from the agent's sandbox. kagent has no workspace-file API; would need a sandbox exec through kagent-api per file. Rejected for now.
3. Also preview `Edit` fragments or every text type. Left as open questions (design §9); the user approved option 1 as written.
