# 117 · Light / Dark theme setting: brief

Updated: 2026-11-16

**Problem.** The app follows the OS appearance only; it can't stay light on a dark Mac or the reverse.

**Request (2026-11-16):** "add settings Light / Dark theme".

**Options considered.**
1. A `data-theme` attribute on `<html>` that the CSS keys on, set from a saved choice or the OS. **Chosen**: plain CSS, one source of truth, switches live.
2. Rewrite `prefers-color-scheme` media rules at runtime through CSSOM. Rejected: clever but fragile and hard to read.
3. Native window appearance only (`NSAppearance`). Rejected: Wails sets it only at window creation and it doesn't reach the webview's media queries reliably.
