# 103: plan

1. **Ticket in Go.** `Service.AgentComputerTicket` (POST `/ticket` with the saved
   token, 30 s timeout, `https`→`wss`). Test: `TestAgentComputerTicket` (token
   sent, ws URL, no-token and 401 errors, token never in the JSON). Done.
2. **Shell.** `showComputer` (main window + `show-agent-computer`) for the tray
   and Settings; `popOutComputer` keeps the window for **Pop out**. Done.
3. **Pane.** `screen.js` (stream, fit, divider, Fill, control, ⌘⎋), markup in
   `index.html`, CSS, wiring in `app.js` (shares the right side with the
   panel). Done.
4. **Verify against a fake desktop-gw.** A Go server in the scratchpad serving
   the real `style.css`/`screen.js` and a fake `/ws/screen` (8 fps JPEG,
   input log). Checked: Live · 7 fps; 50/50 split; click at the canvas centre
   arrives as (638, 400) of 1280x800; nothing is sent before Take control;
   ⌘C is not sent; ⌘⎋ releases; Fill covers the window and the canvas fits a
   2160x796 viewport exactly; Esc leaves Fill; × closes the stream. Done.
5. **Docs.** AGENTS.md §8, ARCHITECTURE.md, DESIGN.md D13 note, pointers in
   006 and 007. Done.
6. **Verify in the app** against the real agent computer (`make app`). Pending.
