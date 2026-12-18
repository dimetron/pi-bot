# 103 Agent computer screen as a split view in the chat window

Status: Implemented
Updated: 2026-11-15
Covers: [`cmd/pibot/main.go`](../../cmd/pibot/main.go), [`cmd/pibot/frontend/`](../../cmd/pibot/frontend/) (`screen.js`), [`internal/desktop/computer.go`](../../internal/desktop/computer.go)

Implemented in commit 2170eea; the manual check in the rebuilt app (section 7) is still pending.
Changes: [007](../007-agent-computer/design.md) (the separate window), [101](../101-agent-computer-in-substrate/design.md) (card actions)
Extended by: [104](../104-agent-computer-clipboard/design.md) (Copy, Paste and Paste password; withdrawn 2026-11-15, the buttons are removed)

## 1. Context and problem

"Open screen" (panel card, tray, Settings) opens the agent computer's viewer in
a second top-level window, `agent-computer` (007 §3, `main.go` `openComputer`).
The user wants it inside the chat window, beside the conversation, so they can
watch an agent drive the desktop while reading its replies, and it must work
when the window is full screen.

An `<iframe>` of the viewer is not possible: desktop-gw serves its page with
`Content-Security-Policy: frame-ancestors 'self'` (`desktop-gw/main.go:152`).

## 2. Goals and non-goals

Goals:

- The screen opens as a right-hand pane in the chat layout, next to the
  transcript, with a draggable divider.
- It can fill the whole window (hiding the sidebar, chats and transcript) and
  works with macOS full screen, in and out, without reconnecting.
- Watch-only by default; **Take control** sends mouse and keyboard.
- The token never reaches the webview. JavaScript only sees single-use tickets.
- The second window goes away. The ↗ "open in browser" action stays.

Non-goals:

- No change to desktop-gw, agent-computer-proxy or the cluster.
- No clipboard sync, audio, file transfer or multi-monitor.
- No per-chat desktops; it is the one shared computer (007, 101).

## 3. Options considered

| Option | How | Why not / why |
|---|---|---|
| A. Native viewer in the chat window (**proposed**) | Go `POST /ticket` with the saved token; the webview opens `wss://<viewer>/ws/screen?ticket=…` and draws JPEG frames on a `<canvas>`, sending input as JSON, the protocol of desktop-gw's own `html-client.html` (~200 lines). | No framing involved. WebSockets have no CORS, and desktop-gw disables its origin check for `/ws/screen` (`screen.go:231`). The token stays in Go. Cost: we keep a copy of the viewer client in sync with desktop-gw's protocol. |
| B. iframe through the Wails asset server | Proxy `/computer/*` to desktop-gw and strip `frame-ancestors`. | Wails serves assets on its own scheme, not HTTP; the viewer's WebSocket can't go through it. |
| C. iframe through a loopback HTTP proxy | Go listens on `127.0.0.1:<port>`, injects the token, strips the CSP. | Works, but any local process could use the token-injecting port, and it is one more listener to secure. |

## 4. User-visible behaviour

**Opening.** "Open screen" on the panel card, the tray's "Agent computer…", or
Settings' "Open screen" all bring the main window forward and open the pane.
The tray no longer opens a second window. If no token is saved, Settings opens,
as today.

**Layout.**

```text
┌ sidebar ┬ chats ┬──── transcript ────┬┃┬──────── screen ─────────┐
│         │       │                    │┃│ ● Live · 8 fps  [Take control] [⤢ Fill] [↗] [×] │
│         │       │                    │┃│ ┌───────────────────────┐ │
│         │       │                    │┃│ │  desktop (aspect fit) │ │
│         │       │                    │┃│ └───────────────────────┘ │
└─────────┴───────┴────────────────────┴┃┴─────────────────────────┘
```

- The pane takes the place of the agent panel while open; the panel's **i**
  button closes the screen and shows the panel again (they share the right
  side; the chat area is too narrow for both).
- Divider: drag to resize, from 320 px to the chat area minus 320 px; the width
  is remembered (`pibot.screenWidth`). Double-click resets to half. The divider
  is focusable (`role=separator`) and ArrowLeft / ArrowRight resize it by 24 px.
- The desktop is scaled to fit the pane, keeping its aspect ratio, never
  upscaled past 2x.
- It stays open when you switch agents or chats: it is the shared computer, not
  tied to one agent.

**Fill and full screen.**

- **⤢ Fill** makes the pane cover the whole window (sidebar, chats and
  transcript hidden). **⤡** or Esc (while not in control) returns to the split.
- macOS full screen (green button or ⌃⌘F) works in both modes; the pane resizes
  and the stream is not reconnected.

**Toolbar status:** `Connecting…`, `Waking the computer…` (shown when the ticket
takes more than 1.5 s, i.e. the computer was asleep; about 4 s), `Live · N fps`,
`Reconnecting…` with the reason, or `Not connected` with the error text and
**Retry** (the pane also retries by itself after 5 s). Every ticket wakes the
computer, so automatic retries stop after 5 retries (6 attempts) without a hello; the pane
then stays `Not connected` with the last reason, and **Retry** starts over.
Retry while a socket is open closes it first.

**Control.**

**Hidden window.** When the document becomes hidden (window closed to the
tray, minimised, another Space), the pane releases control, closes the stream
and shows `Paused while hidden`, so an unwatched stream doesn't keep the
computer from its idle sleep (101). Showing the window again reconnects with a
new ticket.

- Off by default. **Take control** starts sending mouse moves, clicks, wheel
  and keys; the canvas gets a coloured outline and takes keyboard focus.
- While in control, every key goes to the desktop except ⌘ shortcuts, which stay
  with PiBot. **⌘⎋** (Cmd+Esc) or clicking **Release** ends control.
- Ending control (or losing the socket or focus) first sends key-up for every
  held key and button-up for every held mouse button, so nothing stays pressed
  on the desktop. A mouse button pressed on the canvas is released even when
  the pointer lets go outside it (the listener is on the window, and
  coordinates are clamped to the screen).
- If desktop-gw says control isn't allowed (view-only mode), the button is
  disabled with that reason.

**Closing.** × closes the pane and the stream. With no stream and no agent use,
the computer sleeps after 15 minutes (101).

## 5. Design

### 5.1 Go (`internal/desktop`)

- `Service.AgentComputerTicket() (ComputerTicket, error)` (*changed while building:* no
  `control` argument; desktop-gw's `POST /ticket` takes no input and grants
  control unless it runs view-only, so the frontend simply sends no input until
  **Take control**):
  `POST <viewerURL>/ticket` with `Authorization: Bearer <saved token>` and a
  30 s timeout (the first call may wake the computer). Returns
  `{wsUrl, ticket, control}` where `wsUrl` is the viewer URL with `https` →
  `wss` (`http` → `ws`) plus `/ws/screen`. Errors: no token (`no agent computer
  token yet: add it in Settings`), non-2xx (`agent computer ticket: <status> <body first 200
  bytes>`), an empty ticket, network errors as is.
- Tickets are single-use and short-lived (60 s in desktop-gw); the frontend asks
  for a new one on every (re)connect.
- `AgentComputerLink` stays, for the ↗ browser button only. Since 2026-11-15 it is a package function, not bound to the webview: ↗ emits `browser-agent-computer` and Go opens the link, so the token never reaches JavaScript on any path.

### 5.2 Shell (`cmd/pibot/main.go`)

- The tray item and the `open-agent-computer` event (Settings' "Open screen")
  call `showComputer`: check that a token is saved (`AgentComputerLink`, used
  only for that), show and focus the main window and emit `show-agent-computer`
  to it, which opens the pane. With no token, Settings opens, as now. The
  panel card's "Open screen" calls the pane directly, with no Go round trip.
- The `agent-computer` window stays as **Pop out** (user's answer to question
  2): the pane's ⧉ button closes the pane and emits `popout-agent-computer`,
  and Go opens the window as before.

### 5.3 Frontend

- New module `screen.js`: `createScreen({api, toast, load, save, Events,
  beforeOpen, afterClose})` returns `{open, close, isOpen}`
  (`beforeOpen` hides the agent panel and switches to the Agents view,
  `afterClose` restores the panel). It holds the canvas client
  (connect, hello, frame decode with `createImageBitmap` and newest-frame-wins,
  reconnect after 2 s, then 5 s on errors), coordinate mapping from the scaled
  canvas to desktop pixels, and input encoding (`{t, x, y, b, down, dy,
  keysym}`) as in desktop-gw's `input.go`. Key events map `KeyboardEvent.key`
  to X keysyms the way `html-client.html` does.
- `index.html`: an `<aside id="screen-pane">` in `#chat-layout` after
  `.chat-main`, with the toolbar, a divider and the canvas.
- `style.css`: `.chat-layout.screen-open` grid columns for the split;
  `.screen-fill` on `body` hides the sidebar, chats and chat column.
- `app.js`: creates the screen with `createScreen`; `Events.On("show-agent-computer",
  () => screen.open())` (Go emits it after `open-agent-computer` or the tray
  item); the panel card's "Open screen" calls `screen.open()`; the panel **i**
  button closes the screen and shows the panel.

### 5.4 Failure modes

| Case | Result |
|---|---|
| No token saved | Settings opens (as now) |
| Ticket request fails (401, 5xx, network) | pane shows `Not connected`, the error and **Retry** |
| Socket drops | `Reconnecting…`, new ticket after 2 s; 5 s backoff after errors; gives up after 5 retries (`Not connected` + Retry) |
| Computer asleep | first ticket takes ~4 s; status `Waking the computer…` until the hello |
| Webview can't reach the tailnet (unsigned binary, AGENTS.md §4.1) | error with Retry; the signed `.app` works |

## 6. Security and privacy

- Better than today for the token: the webview gets only single-use, 60 s tickets.
  Today's window loads `…/#token=<token>` into a webview.
- There is no control argument on the ticket. Control is gated on the client:
  the frontend sends no input until **Take control**, and the button is enabled
  only when both the ticket's `control` and the stream's hello `control` say
  desktop-gw allows it (it does not when running view-only).
- The ↗ browser button still puts the token in the URL fragment (unchanged, 007).
- No new listener, no egress change, nothing in the cluster.

## 7. Test plan

- `internal/desktop`: `AgentComputerTicket` against an `httptest` server: sends
  the bearer token, maps `https` to `wss`, returns the `control` flag desktop-gw
  sent, errors on no token and on non-2xx, never returns the token.
- Manual (`make app`):
  - Open from the card, the tray and Settings.
  - Watch an agent click around.
  - Drag the divider, Fill and back, macOS full screen in both modes.
  - Take control, type in Chromium, release with ⌘⎋.
  - Close the pane and confirm the computer sleeps after 15 minutes.
  - Sleep the computer from the card, then open the pane and confirm it wakes.
- Frame rate stays at desktop-gw's 8 fps in the split and in Fill.

## 8. Rollout and rollback

App-only. Revert the commit to get the separate window back. Docs in the same
change: AGENTS.md §8 (agent computer bullet), ARCHITECTURE.md, DESIGN.md (D13
note: the viewer is native in PiBot), 006 §3, 007 §3.

## 9. Open questions

Answered by the user (2026-11-14):

1. "show embed split": the screen is an embedded split pane sharing the right
   side with the agent panel.
2. "allow open new window popup": keep the separate window as **Pop out** (⧉).
3. Not answered: watch-only by default, as proposed.
