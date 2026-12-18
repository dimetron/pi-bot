# 103 review

Fresh-eyes review of `frontend/screen.js` and the spec, 2026-11-15, after the code landed.

| # | Severity | Finding | Resolution |
|---|---|---|---|
| R1 | medium/low | `setControl(false)` cleared control before `releaseKeys()`, whose `send()` needs control, so held keys stayed pressed on the desktop after ⌘⎋ or a disconnect. | Fixed: keys and mouse buttons are released first. Verified in the harness: Shift and button-up sent, nothing after. |
| R2 | medium/low | `mouseup` was bound to the canvas, so a drag released outside left the remote button down. | Fixed: window listener for held buttons, coordinates clamped. Verified: up sent at x=1279. |
| R3 | medium/low | Reconnect retried forever, and each ticket wakes the computer, so a computer put to sleep was woken again. | Fixed: stop after 5 tries without a hello; Retry starts over. Verified: 6 sockets, then `Not connected`; Retry went live. |
| R4 | low | Retry while connected opened a second socket without closing the first. | Fixed. |
| R5 | low | A cancelled divider drag kept its `pointermove` listener. | Fixed: ends on `lostpointercapture`. |
| R6 | low | The pane stayed on the old URL/token after Settings changed. | Fixed in `app.js` (006 C3). |
| R7 | medium | The stream keeps running while the window is hidden or another view is shown, which also blocks the computer's idle sleep (101). | Fixed: on `visibilitychange` to hidden the pane drops the stream (`Paused while hidden`) and reconnects when shown. Verified in the harness: new ticket on show. |
| D1 | — | Spec said the ticket asks for `control`, a 15 s timeout, `openScreen()`/`closeScreen()` and the `open-agent-computer` UI event. | Fixed in design.md to match the code. |
