# 006 Desktop app: Wails shell, tray and web UI

Status: Implemented
Updated: 2026-11-15
Covers: [`cmd/pibot/main.go`](../../cmd/pibot/main.go), [`cmd/pibot/frontend/`](../../cmd/pibot/frontend/) (`index.html`, `app.js`, `mascot.js`, `screen.js`, `settings.html`, `settings.js`, `style.css`, `icons/`, `vendor/`), [`Makefile`](../../Makefile), [`build/`](../../build/), [`.dockerignore`](../../.dockerignore)

# 006: Desktop app shell and UI (`cmd/pibot`)

As-built spec: it describes what the code does on 2026-11-15 (updated from 2026-11-14 to fold in specs 100, 102 and 103), not what it should do. The Go service the UI calls (`internal/desktop`) is specified in [005](../005-desktop-service/design.md); method contracts, payload shapes and Service-side limits live there and are not repeated here. Where this spec names a Service method it only says when the UI calls it and what the UI does with the result. The agent computer feature (its settings form, window, panel card, tray item and ingress) is specified in [007](../007-agent-computer/design.md); this spec only lists where it touches the shell.

Related decisions: [D2](../../docs/DESIGN.md) (Wails v3), [D3](../../docs/DESIGN.md) (Markdown in Go), [D5](../../docs/DESIGN.md) (schedules, pausing belongs to the user), [D6](../../docs/DESIGN.md) (notifications from polling), [D7](../../docs/DESIGN.md) (patch the DOM), [D8](../../docs/DESIGN.md) (hand-written frontend), [D9](../../docs/DESIGN.md) (groups are labels), [D10](../../docs/DESIGN.md) (tool cards, diagrams), [D11](../../docs/DESIGN.md) (endpoint is a setting), [D12](../../docs/DESIGN.md) (agent panel). RCA: chat flicker (chat flicker, 2026-11-14). Implemented changes folded into this spec: [100](../100-schedules-in-agent-panel/brief.md) (schedules live in the agent panel's Schedules tab; no sidebar Schedules view), [102](../102-adk-agent-avatars/design.md) (mascots for ADK agents, `mascot.js`) and [103](../103-agent-computer-split-view/design.md) (the agent computer screen as a split pane, `screen.js`). Their own documents hold the rationale; sections 3 and 4 below describe the resulting behaviour.

## 1. Context and problem

The agent team runs in kagent on the k3s server. The user needs a desktop client to chat with an agent, watch scheduled runs, pause or run schedules, and get a notification when a run finishes. The client holds no agent state: everything comes from the kagent controller through `internal/kagent` (gRPC-Web over Tailscale).

`cmd/pibot` is the shell around that client: a Wails v3 application with a main window, a Settings window, a system tray item, OS notifications, an embedded hand-written web UI, and per-OS packaging. The UI is a thin renderer. It calls `desktop.Service` methods through the Wails runtime, listens to events, and keeps only view state.

## 2. Goals and non-goals

Goals (as built):

- One binary per OS (macOS, Windows, Linux) from one codebase, with a window, a tray or menu bar item, and notifications.
- Closing the window keeps the app in the tray.
- No npm and no build step for the frontend; assets are embedded with `go:embed` ([D8](../../docs/DESIGN.md)).
- The kagent endpoint is chosen by flag, environment variable, saved setting or default, and can be changed while the app runs ([D11](../../docs/DESIGN.md)).

Non-goals (not present in the code):

- No agent, schedule or secret creation or editing. Schedules are only paused, resumed or triggered.
- No persistence of alerts, chats or view state in Go. Alerts live in memory in `internal/watch`. The UI stores a few small view preferences in `localStorage` (section 3.21).
- No push channel. Notifications come from polling ([D6](../../docs/DESIGN.md)).
- No sleep/wake control, no voice chat (see [D12](../../docs/DESIGN.md)).
- No automated frontend tests, no screenshot tests (section 7).
- No code signing beyond macOS ad-hoc signing; no notarization, installer or auto-update.

## 3. User-visible behaviour

### 3.1 Windows

| Window | Name | URL | Size (w x h) | Min size | Created |
|---|---|---|---|---|---|
| Main | `main` | `/` | 1180 x 780 | 760 x 520 | at start |
| Settings | `settings` | `/settings.html` | 580 x 740 | 460 x 420 | on first use |
| Agent computer (pop-out) | `agent-computer` | the viewer link from `AgentComputerLink` | 1296 x 860 | 640 x 440 | only on the `popout-agent-computer` event (the screen pane's ⧉ button); background `rgb(17,17,17)`; see [007](../007-agent-computer/design.md) and [103](../103-agent-computer-split-view/design.md) |

Window titles are `pi-bot` (main) and `pi-bot Settings` (settings); the page `<title>` values are the same. The Settings page itself shows the heading `Settings`.

- Closing the main or Settings window (the `WindowClosing` hook) hides it and cancels the close. The pop-out Agent computer window is not hidden: closing it drops its reference and the next pop-out creates it again ([007](../007-agent-computer/design.md)). The process ends only through the tray item "Quit pi-bot" (`app.Quit()`).
- macOS option `ApplicationShouldTerminateAfterLastWindowClosed` is `false`.
- macOS only: the main window uses a hidden-inset title bar, `InvisibleTitleBarHeight` 44 and a translucent backdrop. The page draws a 44 px drag strip (`.titlebar`) at the top of the sidebar. Other platforms use the native title bar; the frontend adds class `non-mac` to `<html>` when the user agent does not contain `Mac OS X`, which hides `.titlebar` and gives `body` the opaque `--bg` colour.
- The Settings window sets only name, title, size, min size and URL; it has no macOS-specific options.
- The agent computer's screen is normally a split pane inside the main window (section 3.14). `showComputer` (tray item "Agent computer…", and the `open-agent-computer` event from the Settings window's "Open screen") shows and focuses the main window and emits `show-agent-computer`, which opens the pane; the panel card's "Open screen" calls the pane directly (no Go round trip). `showComputer` calls `AgentComputerLink` only as a token check: with no saved token it opens the Settings window instead. The separate `agent-computer` window is created only by `popOutComputer` on the `popout-agent-computer` event (the pane's ⧉ button), which also loads the viewer link and falls back to Settings without a token. Its content, token handling and lifetime are in [007](../007-agent-computer/design.md).
- The Settings window is shown by `openSettings`, which runs on the UI thread (`application.InvokeAsync`), creates the window on first call, then `Show()` and `Focus()`. Triggers: the tray item "Settings…", and the sidebar gear button (the page emits the Wails event `open-settings`, which Go handles).

### 3.2 Main window layout

```text
+-----------------+------------------------------------------------------------+
| (44px drag, mac)|                                                            |
| Agents|Alerts(n)                                                             |
| [Search agents ]| +----------+------------------------------+-------------+ |
| [AL][CA][DE]... | | Chats    | (avatar) title            (i)| Agent panel | |
| CODING-AGENTS 3 | | New chat | sub: desc * harness * status | Activity    | |
| (o) Claude      | | [search] |------------------------------| Schedules   | |
| (o) Codex       | | Today    | transcript                   | Library     | |
| ...             | |  chat 1  |   user bubble >              | (340 px,    | |
| MONEY ------- 4 | | Older    | < agent bubble / tool card   |  hidden by  | |
| ...             | | (230 px) | working... [Message....][Send]|  default;   | |
| user * host  [gear]                                          | or screen   | |
+-----------------+----------+------------------------------+-------------+----+
  260 px sidebar          main area: Agents view | Alerts view
```

When the agent computer screen is open it takes the agent panel's place on the right (section 3.14).

- `body` is a two-column grid: 260 px sidebar, the rest `main`. `body` has `overflow: hidden`; panels scroll internally.
- The sidebar has, top to bottom: the drag strip, the tab bar, the search box, the group buttons, the agent list, the footer.
- `main` holds two `section.view` elements (Agents, Alerts); exactly one has class `active`.
- Within the Agents view (`#chat-layout`, a grid): chats column 230 px (0 when hidden), conversation (min 0, fills), agent panel 340 px (0 when closed). With the screen pane open the right column is the pane instead (`--screen-w`, section 3.14).
- Light and dark colours follow `prefers-color-scheme`, all colours are CSS custom properties on `:root` (accent `#7c4dff` light, `#9b7bff` dark; ok `#2fb36b`, warn `#e0a100`, bad `#e5484d`). Base font is 13 px/1.5 with system UI fonts.
- Draggable regions use `--wails-draggable: drag` (class `drag`); interactive controls inside them use class `no-drag`.

### 3.3 Sidebar tabs and footer

- Tabs, in order: Agents (active at start), Alerts. There is no global Schedules tab ([100](../100-schedules-in-agent-panel/brief.md)): schedules are in the agent panel (section 3.13). The Alerts tab has a badge `#alert-badge` showing the unread count, hidden when 0.
- Switching a tab (`showView`) toggles `active` on the tab button and on `#view-<name>`, and hides the search box and the agent list unless the view is Agents. The group button row stays visible on every tab (it is not hidden by `showView`). Switching to Alerts calls `loadAlerts()`.
- Footer: the connection text and the gear button (`title="Settings: kagent endpoint"`).
  - At start the text is `Connecting…`. After `Status`: on error `Cannot reach kagent: <error>` and the footer gets class `error`; otherwise `<user or "connected"> · <host of status.url>`.
  - Clicking the gear emits `open-settings`.

### 3.4 Group buttons and label algorithm

- `renderGroups` builds one button per distinct `agent.group`, sorted by plain string order, preceded by an `AL` button meaning all groups. The group value comes from Go (label `pi-bot/group`, else the agent's namespace; see [005](../005-desktop-service/design.md) and [D9](../../docs/DESIGN.md)).
- Button tooltip: `All groups · <n> agents` for AL; `<group> · <count> agents` for the others. The active button has class `active` and `aria-pressed="true"`.
- If the saved group no longer exists among the agents, the filter resets to all.
- Clicking a button sets the filter, stores it (section 3.21) and re-renders the list.
- Label algorithm (`groupLabels`), groups processed in sorted order, labels unique case-insensitively:
  1. `letters` = the group name with every non-alphanumeric character removed. `words` = the name split on runs of non-alphanumerics, empties dropped.
  2. Candidate list, in order: if there are two or more words, first letter of word 1 plus first letter of word 2; then the first two characters of `letters`; then `letters[0]` plus each later character of `letters` in order.
  3. The label is the first candidate that is exactly two characters long and not yet used (compared upper-cased). If none qualifies, the first two characters of `letters` are used even if already taken (collisions are then possible, for example a one-character group name yields a one-character label).
  4. The label is upper-cased.
- Example from the current roster: `coding-agents` gives `CA`, `ops` gives `OP`.

### 3.5 Agent list

- Search box `#search` (placeholder `Search agents`, `autocomplete=off`, no spellcheck). Filter is case-insensitive substring on display name, on the slug (`ref.name`, compared as typed: the query is lower-cased and the slug is not, so slugs are lower-case DNS names), and on the description. It combines with the group filter.
- The list is one section per group (groups sorted by plain string order). A section header shows the group name (upper-cased by CSS), a hairline rule and the agent count. The count shown is the number of agents that pass the filters.
- Row order inside a section is the order Go returned the agents in. The code comment states Go sorts pinned first, then by name; the UI does not sort.
- Each row: avatar with a ready dot (green when `ready`, tooltip `Ready` or `Not ready`), display name with a star `★` (tooltip `Pinned`) when pinned, and a one-line description, falling back to the slug when the description is empty. Row tooltip: the not-ready reason, else the description, else empty.
- Avatar ([102](../102-adk-agent-avatars/design.md)): when Go sends a `mascot` (`<shape>/<colour>`, set only for agents on the managed ADK runtime), the avatar is that mascot, drawn by `mascotSVG` in `mascot.js` (inline SVG, class `avatar mascot`, colour class `m-<colour>`) with tooltip the display name; it takes precedence over the harness mark. Otherwise, when `agent.icon` is one of `adk`, `claude-code`, `codex`, `cursor`, `opencode`, `hermes`, `openclaw`, `pi`, the harness SVG `/icons/harness/<icon>.svg` is shown with tooltip `Runs on <product>`. Marks other than `adk`, `claude-code` and `openclaw` get class `mono` (inverted in dark mode). Otherwise a letter tile: first character of the display name, upper-cased (`?` if empty), background `hsl(hue 55% 52%)` where `hue` is `h = (h*31 + codepoint) mod 2^32` over the name, then `mod 360`.
- Empty states: when no agent passes the filters the list shows a single section row `No agents`. Before the first load, the list is empty.
- Click selects the agent (section 3.7). Right-click opens the move menu (section 3.6).

### 3.6 Move-to-group menu

- Opened by `contextmenu` on an agent row (default menu suppressed). Title: `Move <display name> to`.
- For an agent with a `mascot` the menu starts with **Change avatar…** (disabled with tooltip `Not created by pi-bot` when `agent.managed` is false) and a separator, above the "Move to" title. It opens the avatar picker (section 3.6a).
- If the agent is not managed by pi-bot (`agent.managed` false): one disabled item `Not created by pi-bot, can't move`.
- Otherwise: one item per existing group (sorted, from all agents regardless of the current filter), the agent's current group shown with a leading `✓ ` and disabled; a separator; a text field (placeholder `new-group`, `aria-label` `New group name`).
- Enter in the field with non-empty trimmed text moves the agent to that text lower-cased. The UI does no DNS-1123 validation; the Service validates (see [005](../005-desktop-service/design.md)) and a rejection is shown as a toast. Empty input does nothing.
- The menu is a fixed-position `div.menu` placed at the click point and clamped inside the window with a 6 px margin; it has `max-height: 70vh` and scrolls.
- Closes on Escape, on a `mousedown` outside the menu (both listeners are attached on the next tick, in the capture phase), or after a choice. Keydown inside the field does not propagate.
- On success: toast `Moved <name> to <group>.` and the agent list is reloaded. On error: toast with the message. The Service also emits the `agents` event, which only the tray listens to.

### 3.6a Avatar picker

- Opened from **Change avatar…** (at the click point) or by clicking the big avatar in the agent panel head (below the avatar; that avatar gets class `editable`, `role=button`, tabindex 0 and Enter/Space also open it). The panel avatar is clickable only when the agent has a `mascot` and is managed.
- A `div.menu.avatar-picker` (`role=dialog`): a preview, a row of the shapes and a row of colour swatches (`role=radiogroup`; each choice is a `role=radio` button), and the actions **Reset to default**, **Cancel**, **Save**. The lists come from `AvatarOptions` (fetched once, then cached); if that fails a toast says `Could not load avatar options.`. The preview and every shape button are drawn in the chosen colour. Initial focus is on the current shape; when opened from the panel avatar, focus returns to it on close.
- Closing reuses the move menu's handling: Escape and a `mousedown` outside close it. The menu is clamped inside the window.
- **Save** calls `SetAvatar(ns, name, "<shape>/<colour>")`, **Reset to default** calls it with `""`. Then the agent list is reloaded and, if that agent is open, its header avatar and panel are redrawn without losing the panel's loaded data. An error is shown as a toast.

### 3.7 Selecting an agent

`selectAgent(agent, sessionId?)`:

1. If a turn is running it is stopped first (`Stop`).
2. Header: title is the display name; subtitle is the non-empty parts of: description, `harness <harness>`, and the not-ready reason (or `not ready`), joined by ` · `. The header avatar is replaced.
3. Controls `New chat`, chat search, message box, Send and the panel toggle are enabled.
4. The previous conversation is cleared immediately: the chat list shows `Loading…`, the transcript shows a spinner and `Loading <name>…`, the chat search is emptied.
5. `Sessions` loads the chats and opens `sessionId` if given, else the newest chat, else an empty new chat. If the user picked another agent in the meantime the result is dropped.
6. On success the message box gets focus (if the agent is still selected).

If `Sessions` fails, the chat list is empty and the transcript shows a failed bubble `Could not load chats: <error>`; a toast is also shown.

### 3.8 Chats list

- Header: `Chats`, a `New chat` button (disabled until an agent is selected and while a turn runs), and a search box `Search chats` (disabled until an agent is selected).
- `☰` in the conversation header hides or shows the chats column (title `Hide chats` / `Show chats`, `aria-expanded`). The choice is stored (section 3.21); default shown.
- Rows are sorted by `updatedAt` descending; a row without a time sorts first (a chat just created). Group headings: `Today`, `Yesterday`, `Older`, by local calendar days. A missing time or one starting with `0001` counts as Today.
- Row: the chat name (`Untitled` when empty), the time (`when`: `HH:MM` if today, else date and time in the locale), and a `×` delete button visible on hover (always visible once armed). Row tooltip is the name.
- Chats are named by Go (`Sessions` names unnamed chats). For a chat created in the UI, the row shows `title(text)` of the first message until the list is refreshed: whitespace collapsed to single spaces, trimmed, truncated to 20 characters (code points) with `...` appended when longer. After each finished turn the list is reloaded without reopening, to pick up the real name and time.
- The chat search filters by case-insensitive substring of the name. Empty states: `No matching chats.` (query set) and `No chats yet.`.
- Selecting a chat is ignored while a turn runs (the list is dimmed to 55 % opacity and not clickable, the active row stays full opacity) and when it is already open.
- A chat opened from outside the list that is not in it (for example a scheduled run opened from a notification) is shown as an extra first row named `Scheduled run`.
- Delete takes two clicks: the first click turns the button into a red `Delete?` for 3 seconds; a second click within that time calls `DeleteSession`. Clicking the row's delete button never selects the row. Deleting is refused (no-op) while a turn runs. On success the row is removed; if the deleted chat was open, an empty new chat opens. On failure a toast is shown and the list is unchanged.
- New chat: opens an empty conversation (`New chat with <name>.`) and focuses the message box. The Service creates the session on the first send.

### 3.9 Transcript and composer

- Opening a chat (`openSession`): the chat list re-renders, the agent panel's sandbox row refreshes, the transcript shows a spinner `Loading conversation…`, then `History` supplies the messages, which `transcriptNodes` turns into nodes (non-tool messages as bubbles, tool messages as groups, section 3.11). A failure of `History` is treated as an empty history. If the user switched chat or agent meanwhile, the result is dropped. Empty: `No messages yet.`. After rendering, the transcript scrolls to the bottom and Mermaid blocks are drawn.
- Each message is rendered from the Service's `Rendered` entries: role `user` shows plain text (`white-space: pre-wrap`, never HTML); role `agent` shows the HTML string from Go (goldmark, raw HTML omitted); role `tool` is folded into a tool group (section 3.11), with screenshot previews after a result that has images.
- Message chrome: a meta line (author in a colour derived from the name, `hsl(hue 55% 50%)`, and the time) above the bubble. User messages show only the time. The author defaults to `Agent`. Bubbles are at most `min(760px, 86%)` wide, text is selectable.
- Composer: a `textarea` (1 row, placeholder `Message`) that grows with its content to a maximum of 180 px, then scrolls; a `Send` button; a `Stop` button (hidden until a turn runs).
- Keyboard: Enter submits; Shift+Enter inserts a newline; Enter during IME composition does nothing special (not submitted).
- Submit rules: ignored when the trimmed text is empty, no agent is selected, or a turn is already running. Otherwise the user bubble is appended with the current time, the box is cleared and resized, a `Agent working…` spinner row is appended, and Send is replaced by Stop while `New chat` is disabled and the chat list is dimmed. Then `Send(ns, name, sessionId, text)` returns `{messageId, sessionId}`. For a chat that had no id the returned id becomes current and a row is added at the top with the `title(text)` name. If `Send` rejects, the spinner is removed, a red failed bubble with the error is appended and the busy state is cleared (no toast).
- Stop calls `Stop(messageId)`; an error is shown as a toast. The turn ends when the Service sends `done`.
- Stick-to-bottom: after each event the transcript scrolls to the bottom only if it was within 80 px of the bottom before the update.
- Failed bubbles (class `failed`) have a red border and text.
- Message actions (`messageActions`): every bubble has an action row under it, shown on hover or keyboard focus (always shown on devices without hover; hidden on failed bubbles).
  - **Copy** (every message) writes the message's Markdown source to the clipboard: `data-md` on the message node (set from history or from the stream's `ChatUpdate.Markdown`), else the bubble's visible text. The icon turns into a check for 1.2 s; a clipboard error is a toast `Could not copy: <error>`.
  - **Replay** (own messages only, tooltip `Send again`) puts the message text into the composer and submits it. While a reply streams it only shows the toast `Wait until the agent finishes its reply`.

### 3.10 Streaming events and morphing

The UI listens to the Wails event `chat`. Each event has `messageId`, optional `html`, `event {kind, partId, author, tool, text}`, `done`, `error`. Events whose `messageId` is not the running turn's are ignored. By `event.kind`:

| kind | UI action |
|---|---|
| `delta` | One bubble per `partId` (created on first sight, inserted before the working row, author from the event). The bubble body is updated with `up.html` through `patchLater`. A new bubble also ends the current tool group, so later tool calls start a new group. |
| `tool` | One card per `tool.callId`. On first sight it is created and appended to the turn's current tool group; if there is none, a new group is created and inserted before the working row. A repeated event updates the card only if the new event is `done` or the card is still running, so a finished card is never reset. Then the group label is refreshed (live). If the tool carries images and this call id has no preview yet, a screenshot preview is inserted before the working row and the current group is ended (section 3.11). |
| `status` with text | Replaces the text of the working row. |
| `failed`, or `up.error` set | Inserts a failed bubble with `event.text` or `up.error`. |
| `input-required` | Inserts an agent bubble with `event.text` or `The agent needs more input.`. |

The kinds are tested as one if/else chain in the order shown, so `up.error` produces a failed bubble only when `event.kind` is not `delta`, not `tool` (with a `tool` payload) and not `status` (with text). A `status` event without text, and any unknown kind, do nothing.

When `up.done` is true: every group of the turn gets its final label (not live), the working row is removed, the turn is cleared, Send/Stop and `New chat` return to idle, the message box gets focus, any pending patch is flushed at once, Mermaid blocks in each streamed bubble are drawn, and the chat list is reloaded without reopening.

Morphing ([D7](../../docs/DESIGN.md), RCA (chat flicker, 2026-11-14)):

- `patchLater(target, html)` stores the latest HTML per bubble and schedules one `requestAnimationFrame` flush. If several events arrive in one frame only the last HTML per bubble is applied.
- The flush parses each HTML string into a `<template>` and calls `morph(bubble, template.content)`.
- `morph` makes the target's children equal the new children by index: a missing child is appended; an equal node (`isEqualNode`) is kept; two text nodes get their `nodeValue` updated; two elements with the same node name and identical attribute sets are morphed recursively; anything else is replaced; surplus trailing children are removed.
- Finished paragraphs, code blocks and text selections inside them are therefore not recreated.
- The frame flush keeps the bottom stick rule of section 3.9.
- Go holds back marker-only trailing lines and drops repeated snapshots; that half is in [005](../005-desktop-service/design.md). Both halves must be kept together.

### 3.11 Tool groups, tool cards and screenshots

Tool calls are not shown as separate messages. A run of consecutive tool calls is folded into one collapsed group, and images a tool returned are shown outside it.

**Group** (`toolGroup`, `updateGroup`):

- A `div.msg.agent.tool-group-msg` holding the usual meta line (author and time, when the first tool message has them) and a collapsed `details.tool-group`. Its summary row has a spinner (visible only while the turn runs a call), a label, and up to three distinct tool names joined by `, ` with ` +<n>` for the rest. The cards are in `.tool-group-body`.
- Label while the turn is live and at least one card is `running`: `Working… · <n> step(s)`. Otherwise `Used <n> tool(s)`, plus ` · <k> failed` when some cards are in the `error` state. Singular for 1.
- Stored chat (`transcriptNodes`): consecutive `tool` messages go into one group, created from the first message's author and time. A non-tool message ends the group. A tool message with images ends it too, after its own card (below). Every group gets its final label when the transcript is built.
- Live turn: the turn keeps the current group. A tool event for an unknown call id creates a group if none is current. A `delta` bubble, or a screenshot preview, ends the group. Live groups have no author, because live `tool` events carry none (`internal/chat` `toolEvents`), so the live meta line shows only the time. When the turn is done every group is relabelled as not live.

**Card** (`toolCard`, `updateToolCard`):

- One `details.tool` per call. Summary row: a `⚙` glyph, the tool name (`tool` if missing), a one-line summary (ellipsised), and the state text: `running…`, `done` or `error`. The card carries `data-state` (`running`, `done`, `error`) and `data-call`, and a tooltip `<server> · <name>` when the tool has a server, else the name.
- The expanded body shows `Arguments` and `Result` in `pre` elements. All tool text is set with `textContent`, never as HTML. While not done the result reads `Waiting for the result…`; when done it shows the result or `(no output)`. Images are not part of the card body.
- The state is `error` when `tool.isError`, else `done` when `tool.done`, else `running`. The 64 KB result cap is applied in Go ([D10](../../docs/DESIGN.md)).
- Cards are native `<details>`, so keyboard toggling is the platform's (Enter/Space on the summary). The CSS rule `.tool-msg` no longer matches any element the script creates.

**Screenshot preview** (`shotPreview`):

- When a tool result carries `images`, a `div.msg.agent.shot-msg` follows the group (stored chat: right after the message; live: when the tool event arrives, once per call id). Its meta line reads `Screenshot · <tool name>` and the time. The `author` argument is not used.
- One `figure.shot` with an `img` per image whose media type is `image/png`, `image/jpeg`, `image/gif` or `image/webp`; other types are skipped. The `src` is a `data:` URL, the image is lazy-loaded, capped at 360 px high and the page width, and has the tooltip `Click to enlarge` and alt `Screenshot from <caption>`. The caption is the tool name, plus ` (<i>/<n>)` when there are several images.
- Clicking an image opens the lightbox (`openLightbox`): a full-window dark overlay (`div.lightbox`, `role=dialog`) with the image at up to the window height minus 80 px and the caption beneath. Clicking anywhere or pressing Escape removes it; the Escape listener is on the document in the capture phase and is removed on close. The Library uses the same lightbox (section 3.13).

### 3.12 Mermaid blocks and zoom toolbar

- After a chat opens or a turn ends, every `pre > code.language-mermaid` under the rendered node is processed. If there are none, the 5 MB script is not loaded.
- `/vendor/mermaid.min.js` (mermaid 12.2.0, MIT; provenance and SHA-256 in `vendor/README.md`) is loaded once, on first need, by appending a `<script>`. On load, Mermaid is initialised with `startOnLoad: false`, `securityLevel: "strict"`, theme `dark` if `prefers-color-scheme: dark` matches at that moment, else `default`. A load failure is logged (`Service.Log`) and the code blocks stay as code; the next call retries.
- Each block is validated with `mermaid.parse(source, {suppressErrors: true})`. A block that does not parse or fails to render stays as code, gets class `diagram-error` and a tooltip `Diagram not rendered: <reason>`; Mermaid's scratch node `d<id>` is removed.
- A rendered block becomes `figure.diagram` (tooltip `Mermaid diagram`) with a toolbar, the SVG, and a hidden copy of the source `pre`.
- Toolbar, left to right: `−`, the level button, `+`, `Source`.
  - Initial level `Fit`: the SVG is capped at the bubble width (`max-width: 100%`) and never enlarged.
  - Steps: 25, 50, 75, 100, 125, 150, 200, 250, 300, 400 percent of the SVG's natural `viewBox` width (fallback: its current rendered width).
  - From Fit, the current scale is the rendered width divided by the natural width (1 if unknown). `−` selects the largest step below the current scale minus 0.01, or 25 % if none. `+` selects the smallest step above the current scale plus 0.01, or 400 % if none. At a set level, steps are taken from that level.
  - At a set level the SVG width is `round(natural x level)` px with `max-width` removed and the figure gets class `zoomed` (the frame scrolls). The level button then reads `<n>%` (tooltip `Back to fit`); clicking it returns to Fit (tooltip `Fit to width`).
  - `Source` toggles class `show-source` (diagram hidden, source `pre` shown); the button then reads `Diagram`. In source mode the `−`, level and `+` buttons are hidden (CSS), so only the toggle remains.
  - The toolbar is its own row above the diagram, right-aligned, at 55 % opacity until the figure is hovered, in source mode or zoomed (then 100 %). A zoomed frame has `max-height: 70vh` and scrolls in both directions.
- Live replies are drawn only after the turn is done, so partial diagrams never show errors.

### 3.13 Agent panel

- Opened by the `i` button in the conversation header (disabled until an agent is selected); closed by the `×` in the panel or the `i` button again. `aria-expanded` follows. Default closed; the choice is stored (section 3.21) and applied once at start.
- Panel head: large avatar (clickable for ADK agents, section 3.6a), display name, description (or slug), and the tab bar. With no agent selected it says `No agent selected` / `Pick an agent to see its runs, schedules and files.`.
- Tabs: **Activity** (default), **Schedules** and **Library** (`role=tab`). The Schedules tab label carries a count of the agent's schedules (hidden at zero). The chosen tab is remembered in `localStorage` key `pibot.panelTab` (an unknown value falls back to Activity) and restored at page load; the Library filter is not stored and resets to All when the page reloads.
- Changing the selected agent resets the panel's cached data, "show more" state, the expanded schedule and the library. "Changed" means a different agent object, so reloading the agent list (after a move or a settings change) also resets the cache; saving an avatar for the open agent is the exception and keeps the loaded data (section 3.6a). The panel reloads when opened or when the agent changes; opening a chat only refreshes the sandbox row. A schedule switch re-renders from the cached data without calling `AgentPanel` again.

Activity (rendered at once from the agent object; it contains no `AgentPanel` data):

| Section | Content |
|---|---|
| Computer, chat sandbox row | A card `This chat's sandbox` with the chat's Substrate state (`SessionComputer`): `READY` Awake, `SUSPENDED` `Asleep: wakes on the next message`, `CREATING` `Starting…`, `FAILED` Failed, `DELETING` Deleting, `DELETED` Deleted, unknown values shown raw. With no chat: `No chat open. Each chat runs in its own Substrate actor.` While loading: `Checking…`. On error: `Unknown (<error>)`. Refreshed whenever a chat is opened. No sleep or wake button for chats. With a chat it also shows: the sandbox ID as text (the actor `session-<id>`, tooltip `Substrate actor`; a dash when unknown); the checkpoint count and the latest time (`<n> checkpoint(s) · latest <time>`, or `No checkpoints yet`); and two buttons, disabled with the tooltip `Wait until the agent finishes its reply` while a reply streams. **Checkpoint** calls `CheckpointSession(ns, name, sessionId)` (toast `Checkpoint saved`, then the row refreshes). **Clone chat** calls `CloneSession(ns, name, sessionId, <chat name>)` (toast `Chat cloned`), reloads the chat list and opens the clone. While a button runs it is disabled and reads `Saving checkpoint…` / `Cloning…`; an error is a toast. There is no Copy button for the ID. |
| Agent computer card | Only for an agent whose tool list contains `mcp-desktop`: a card `Agent computer` with the sandbox state line (Awake, Asleep, Starting, Not started, or `Shared desktop · status unknown`; read by `AgentComputerStatus`, never waking it) and a button row: Wake / Sleep (`WakeAgentComputer`, `SleepAgentComputer`), `Open screen` (opens the split pane directly through `screen.open()`, section 3.14) and a `↗` button that emits `browser-agent-computer`; Go builds the viewer link and opens it in the system browser (with no token, the Settings window). Specified in [007](../007-agent-computer/design.md) and [101](../101-agent-computer-in-substrate/design.md). |
| Info card | `Runs on` (harness), `Model` (model config), `Tools` (comma list or `none`), `Status` (`Ready` or the reason), `Revision` (first 12 characters, full value in the tooltip); missing harness, model and revision values show a single dash character (U+2014). A collapsible `Instructions` block shows the agent's system prompt text when present. |

Schedules tab (spec [100](../100-schedules-in-agent-panel/brief.md); one `AgentPanel` call feeds it; a failure shows a failed bubble `Could not load schedules: <error>`; a spinner `Loading schedules…` shows only on the first load for the agent):

| Section | Content |
|---|---|
| Upcoming | One row per schedule (the Service sorts active first, then by next run, then name): clock glyph, name, `<phrase> (<time zone>)` plus ` · next <time>` when active and a next run exists, or ` · paused`; and an on/off switch (`role=switch`, `aria-label` `<name> enabled`, tooltip `Active: pause` / `Paused: turn on`). Toggling calls `SetPaused(id, paused)`; the switch is disabled during the call; on error it reverts and a toast shows. Empty: `No schedules.` Clicking a row expands it (one at a time, `aria-expanded`, kept in `panel.openSchedule`): the raw cron and time zone (`<cron> · <time zone or "UTC">`), the prompt clamped to 6 lines with a `Show all` link (shown when the prompt has more than 6 lines or 400 characters; `(no prompt)` when empty) and a **Run now** button. Run now calls `RunNow(id)`, shows the toast `Started <name>.` and reloads the panel data so the run appears under Recent runs; on error the button returns and a toast shows. |
| Recent runs | The agent's scheduled-run executions across all its schedules, newest first (up to 20). One row per run: state dot, schedule name, `<State label>[ · run now] · <time>`, a chevron. The row opens the run's session; it is disabled without a session id; tooltip is the failure text or `Open this run`. State labels: `SUCCEEDED` Succeeded, `FAILED` Failed, `TIMED_OUT` Timed out, `CANCELED` Canceled, `RUNNING` Running, `PENDING` Pending, else the raw state or `Unknown`. Empty: `No scheduled runs yet.` |

Both lists show the first five rows and a `Show more (<n>)` / `Show less` toggle.

Library (`Library` call, loaded when the tab is first opened for an agent; spinner text `Collecting links and files from recent chats…`; failure shows `Could not load the library: <error>`):

- Filter chips: All (default), Links, Files, Media, by the item's `kind` (`link`, `file`, `media`).
- Items are grouped `This week` (within the last 7 days by `at`) and `Older`. Empty groups are hidden. Empty states: `No links or files in recent chats.` or, with a filter, `Nothing of this kind in recent chats.`.
- Row: a kind glyph (`↗` link, `▤` file, `▣` media), the name, and a sub-line of the path (if different from the name), `in “<chat>”`, and `via <how>` unless the origin is `mentioned`. An item with an `http(s)` URL opens it in the system browser (`Browser.OpenURL`); others open the chat they appeared in. Go keeps a file part's URL only when it is `http(s)` (`TestLibraryCollectsLinksAndFiles`), and the click checks again, so an agent can't hand `file:` or app-scheme URLs to the OS opener.
- Screenshot items (the Service sets `image`, a data URL; see [005](../005-desktop-service/design.md)): when the `image` is a `data:image/png|jpeg|gif|webp;base64,` URL the row shows a 56 x 36 px thumbnail instead of the glyph, the sub-line also gets the time, the tooltip is `Show the screenshot`, and clicking opens the lightbox with the caption `<name> · <chat>` (section 3.11). An image that does not match falls back to the glyph row and opens the chat. Screenshots appear under the Media filter like any `media` item.

### 3.14 Agent computer screen pane (spec 103)

The screen of the shared agent computer is drawn in the main window, beside the conversation (`screen.js`, `#screen-pane`; the module exports `createScreen({api, toast, load, save, Events, beforeOpen, afterClose})` and returns `{open, close, isOpen}`). The full rationale, protocol and failure modes are in [103](../103-agent-computer-split-view/design.md); here is how it sits in the shell.

- **Opening:** the panel card's `Open screen` calls `screen.open()`; the tray item and the Settings window's "Open screen" go through Go (`showComputer` emits `show-agent-computer`, which calls `screen.open()`). `beforeOpen` switches to the Agents view, remembers whether the agent panel was open, and hides the panel; the pane takes the panel's grid column. `afterClose` brings the panel back if it was open. The panel's `i` button while the screen is open closes the screen and shows the panel.
- **Stream:** Go returns a single-use ticket (`AgentComputerTicket`); the webview opens desktop-gw's `/ws/screen` with it and draws JPEG frames on a canvas. The token never reaches JavaScript. Status text: `Connecting…`, `Waking the computer…` (after 1.5 s without a ticket), `Live` / `Live · <n> fps`, `Reconnecting…`; on a ticket error `Not connected` plus the error and a **Retry** button (also retried automatically after 5 s). With no saved token the pane closes, shows a toast and emits `open-settings`.
- **Layout:** the divider (`role=separator`, focusable) resizes the pane from 320 px to the shared width minus 320 px; drag, double-click for half, or ArrowLeft / ArrowRight (24 px steps). The width is stored in `pibot.screenWidth`. **⤢ Fill** covers the whole window (`body.screen-fill`); Esc returns when not in control.
- **Control:** watch-only until **Take control**; the button is disabled when the hello message from desktop-gw says control is not granted. ⌘ shortcuts stay with PiBot and ⌘⎋ releases.
- **Toolbar:** ⧉ closes the pane and emits `popout-agent-computer` (Go opens the pop-out window, section 3.1); ↗ emits `browser-agent-computer` and Go opens the viewer link in the system browser; × closes the pane and the stream.

### 3.15 Alerts view

- Header `Alerts` with `Mark all read`, and the note `Finished scheduled runs since pi-bot started.`.
- `Alerts` is called when the tab opens. A failure is treated as an empty list and no toast is shown. Empty: `Nothing yet. Finished scheduled runs show up here and as notifications.`.
- Card per alert, in the Service's order: avatar (harness icon if the agent is in the list), schedule name, `<agent slug> · <time>`, a state pill, and the summary excerpt if present. Unread cards have an accent border. A card with a session has an `Open` button, which calls `MarkRead(id)` then opens the agent and session. If `MarkRead` fails the session is not opened; the rejection is only logged (no toast). The same applies to `Mark all read`. The avatar is a harness mark only when the agent is in the loaded list, else a letter tile from the slug.
- `Mark all read` calls `MarkRead("")` and reloads the list.
- The unread badge: the `alert` event increments it by one and reloads the list if the Alerts view is active; the `alerts` event (sent by the Service after `MarkRead`) sets it to the given number. The UI does not read the unread count at start: after a launch or a settings reload the badge is blank until the next event, while the tray label uses `watcher.Unread()` directly.

### 3.16 Cross-view navigation

`revealAgent(ref, sessionId?)` is used by the tray, notifications and alerts. If the agent is not in the loaded list it loads the list first; if it is still missing it uses a stub (display name = slug, ready, no group). Then: switch to the Agents view, set and store the agent's group as the filter when it has one, clear the search box, select the agent (opening `sessionId` if given), and scroll the active row into view.

Events handled by the UI: `open-view` (data `alerts`: switches tab; the handler passes any value to `showView`, but only `alerts` is emitted), `open-agent` (data: agent ref), `open-session` (data: `{namespace, name, sessionId, alertId}`: marks the alert read if `alertId` is set, then reveals the agent and session when `name` and `sessionId` are present).

### 3.17 Settings window

Fields and behaviour (`settings.html`, `settings.js`; calls: `Settings`, `TestEndpoint`, `SaveSettings`, plus `SaveAgentComputer` for the agent computer form; contracts in [005](../005-desktop-service/design.md)):

- Title `Settings`; one input `kagent endpoint (Tailscale)` (type `url`, placeholder `https://kagent.<tailnet>.ts.net`); a hint with the built-in default; a line saying which source is in use; a result line (`role=status`); buttons `Use default`, `Test connection`, `Save`; a footer `Saved in <path>`. The form has `novalidate`.
- On load the form is filled from `Settings`: URL (empty if none), default, saved-file path (`(not available)` if empty), and the source note:
  - `flag`: `In use now: the -url flag. A saved value applies after a restart without that flag.`
  - `env`: `In use now: PIBOT_KAGENT_URL. A saved value applies after a restart without that variable.`
  - `settings`: `In use now: this saved setting.`
  - `default`: `In use now: the built-in default.`
- `Test connection`: result `Connecting…`; `TestEndpoint(value)`; on `error` shows `Cannot reach kagent: <error>` (error style), else `Connected to <host> as <user or "unknown user">.` (ok style). It does not save or switch.
- `Save` (also Enter in the field): result `Saving…`; `SaveSettings(value)` (rejects a malformed URL; the message is shown); the form is refreshed with the returned view; then `TestEndpoint` on the saved URL: `Saved, but kagent is not reachable: <error>` (warn) or `Saved. Connected as <user>.` (ok).
- `Use default`: result `Restoring the default…`; `SaveSettings("")`, refresh the form, result `Using the built-in default.` (ok style). It does not test the connection. Any error is shown in the result line (error style).
- While any action runs, the three buttons and the input are disabled. This covers only the endpoint form.
- A second form, `Agent computer` (viewer URL, token as a password field, buttons `Open screen` and `Save`, a result line), sits below the endpoint form and above the `Saved in <path>` footer. It is specified in [007](../007-agent-computer/design.md): `Save` calls `SaveAgentComputer(url, token)`, and `Open screen` checks `agentComputerTokenSet` from `Settings()` (an error line when unset) and then emits `open-agent-computer`. After a save, `show(view, form)` refills only the form that was saved, so an unsaved edit in the other form survives (since 2026-11-15).
- Saving makes the Service emit `settings`. The main window handles it (section 3.18) and Go refreshes the tray.
- If the settings path cannot be determined at start, Go never calls `ConfigureSettings`; the window then shows whatever error the Service returns for `Settings` (the result line).

### 3.18 Settings event in the main window

On the Wails event `settings`: a running turn is stopped; agent, agent list, chats and session are cleared; the list re-renders (with no agents, the in-memory group filter falls back to all, but the stored `pibot.group` is not rewritten and is not re-read until the page reloads); the header title returns to `Choose an agent` and the subtitle is emptied (the header avatar is not reset); the chat list is emptied; the controls are disabled; the panel's selected agent is forgotten and the Activity and Library lists are emptied (panel name, description and the cached data objects are not touched, and are replaced when an agent is selected again); the transcript shows `Pick an agent on the left to start.`; the footer shows `Connecting…`; then the start sequence runs again (`Status`, and `Agents` if `Status` has no error).

### 3.19 Tray / menu bar

Menu items, in order (rebuilt on every change):

1. `Open pi-bot`: shows and focuses the main window.
2. separator
3. Pinned agents, as direct items (no separator after them). An item is the display name, plus ` (not ready)` when not ready; clicking shows the window and emits `open-agent` with the agent ref.
4. `All agents` submenu, only when at least one agent is known: one submenu per group (groups sorted by plain string order, agents sorted by lower-cased display name, ties keep list order), each agent item as above.
5. separator
6. `Alerts` or `Alerts (<n> new)` when unread is above zero: shows the window, emits `open-view` `alerts`.
7. `Refresh agents`: reloads the agent list for the tray (it does not reload the main window's list).
8. separator
9. `Agent computer…` (`openComputer` = `showComputer`): shows the main window and opens the screen pane (section 3.14), or opens the Settings window when no token is saved ([007](../007-agent-computer/design.md), [103](../103-agent-computer-split-view/design.md)).
10. `Settings…`, `Quit pi-bot`.

There is no Schedules item: schedules are in the agent panel ([100](../100-schedules-in-agent-panel/brief.md)).

Icon and label:

- macOS: the embedded `tray.png` is set as a template icon, and the label holds the unread count as text (empty at zero).
- Windows and Linux: the colour `appicon.png` is the icon. The label is never set (on Linux, Wails v3.1.0 `SetLabel` dereferences nil D-Bus properties when no StatusNotifier host runs, and crashes).
- Tooltip is `pi-bot`, or `pi-bot · <n> new` when unread is above zero, on every platform.
- The tray's agent list is loaded at start, after the `agents` event, after the `settings` event, and on `Refresh agents`. If loading fails it logs `tray: list agents: <err>` and keeps the old menu.
- The menu is rebuilt when an alert arrives (`refreshAlerts`; a nil tray, possible before construction, is ignored).

### 3.20 Notifications

- Authorisation is requested once, when Wails raises `ApplicationStarted`. If denied or erroring, Go logs `notifications not authorized (ok=… err=…); is the app running from a bundle?` and carries on.
- For each new alert from the watcher (see [005](../005-desktop-service/design.md) and `internal/watch`): the `alert` event is emitted to the UI, the tray is rebuilt, and a notification is sent:
  - ID: the alert id. Title: the agent's slug (`Agent.Name`, not the display name), plus ` · <state>` when the state is not `SUCCEEDED`. Subtitle: the schedule name. Body: the summary excerpt. Thread id: the agent name.
  - Data: `namespace`, `name`, `sessionId`, `alertId`.
  - A send error is logged (`notification: <err>`), never shown.
- Clicking a notification (an error result is ignored) shows and focuses the main window and emits `open-session` with the notification's data, which opens the agent and session and marks the alert read (section 3.16).
- Notifications need the bundled app and system permission on macOS (see section 4.5).

### 3.21 Persisted per-viewer state (`localStorage`)

| Key | Values | Default | Written when | Read |
|---|---|---|---|---|
| `pibot.group` | group name, or empty for all | all | a group button is clicked; `revealAgent` selects a group | at page load |
| `pibot.chats` | `shown`, `hidden` | shown | the chats column is toggled | at page load (`hidden` hides it) |
| `pibot.panel` | `open`, `closed` | closed | the panel is opened or closed | at page load (`open` reopens it, after `start()` is called) |
| `pibot.panelTab` | `activity`, `schedules`, `library` | `activity` | an agent panel tab is chosen | at page load (unknown values give `activity`) |
| `pibot.screenWidth` | pane width in px | half of the shared width | the divider is dragged, double-clicked or moved with the arrow keys (`screen.js`) | when the screen pane opens |

All reads and writes are wrapped in try/catch (`load` / `save` in `app.js`, passed to `screen.js`); when storage is unavailable the UI uses defaults and nothing fails. Nothing else is persisted by the UI. The Settings window has its own origin state and stores nothing.

### 3.22 Links, toasts, logging

- A click on any `a[href]` is intercepted (default prevented). Only `http://` and `https://` URLs are opened, with `Browser.OpenURL` (system browser). Other links (relative, `mailto:`, `javascript:`) are swallowed and do nothing.
- Toast: a single `div.toast` appended to `main`, absolutely positioned 16 px from the right and 80 px from the bottom, at most 420 px wide, white text on the red `--bad` colour. The next toast replaces it; it is removed after 6 seconds. Used for failed actions (guard) and the move result.
- Page errors are sent to the app log through `Service.Log`: `error: <message> at <file>:<line>` for `window` errors, `rejection: <reason>` for unhandled rejections, plus `status: <json>` and `agents: <count>` or `agents failed: <err>` at start and Mermaid load failures. Toasts and failed bubbles are not logged.

## 4. Design

### 4.1 Startup sequence (`main.go`)

1. Flags: `-url` (string, default empty; "kagent UI origin (gRPC-Web under /api); overrides PIBOT_KAGENT_URL and Settings") and `-poll` (duration, default `1m`, "how often to check scheduled runs"). No other flags.
2. Resolve the settings path with `settings.Path()`; an error is logged (`settings: <err>`) and the path stays empty.
3. Resolve the endpoint (section 4.2) and log `kagent endpoint <url> (from <source>)`.
4. Env `KAGENT_TOKEN` is read once and passed to `kagent.NewScoped(url, token, <startup url>, kagent.DefaultURL)` for the main client and the Dial used by Settings Test: the token goes only to those two hosts, so a URL typed into Settings never receives it (since 2026-11-15). Empty means no token.
5. Create the notification service, the watcher (`watch.New(client, onAlert)`) and `desktop.New(client, url, watcher, emit)`. `emit` forwards to `app.Event.Emit` and does nothing while `app` is nil.
6. If a settings path exists, `ConfigureSettings` is called with the path, the source, `kagent.DefaultURL` and the dial function.
7. Create the application: name `pi-bot`, description `Personal agent team on kagent`, icon `appicon.png`, services = the desktop Service and the notification service, assets from the embedded `frontend` directory (`AssetFileServerFS`), macOS option from section 3.1.
8. Create the main window, hooks, the Settings opener, `showComputer` and the pop-out window opener `popOutComputer`, tray, event handlers.
9. On `ApplicationStarted`: request notification authorisation, load the tray's agents, and run `watcher.Run(app.Context(), poll)` in goroutines.
10. `app.Run()`; an error ends the process with `log.Fatal`.

### 4.2 Endpoint precedence

`endpoint(flagURL, settingsPath)` returns `(url, source)`:

1. `-url` flag if non-empty: source `flag`.
2. Env `PIBOT_KAGENT_URL` if non-empty: `env`.
3. If the settings path is non-empty: load `settings.json`; on a load error log `settings: <err>` and fall through; if `KagentURL` is non-empty: `settings`.
4. `kagent.DefaultURL`: `default`.

The source is passed to the Settings window so it can say why a saved value is not in use (section 3.17). The URL is not validated here.

### 4.3 Frontend modules and Service calls

The frontend is plain ES modules served from the embedded directory; the HTML pages load `/wails/runtime.js` (served by Wails) and their script. Service calls go through `Call.ByName("github.com/dimetron/pi-bot/internal/desktop.Service.<Method>", ...args)`.

| File | Role |
|---|---|
| `index.html` | Static skeleton of the main window: sidebar, two views (Agents, Alerts), chat layout, agent panel, screen pane. Title `pi-bot`. Loads `style.css`, `runtime.js`, `app.js`. |
| `app.js` | Main-window logic: helpers (`el`, `hue`, `avatar`, `when`, `toast`, `guard`), views, agents, move menu and avatar picker, chats, the agent panel (Activity, Schedules, Library), Mermaid, tool groups and cards, screenshot previews and the lightbox, message actions, chat streaming, alerts, start. |
| `mascot.js` | `mascotSVG("<shape>/<colour>")`: the ADK mascots as inline SVG ([102](../102-adk-agent-avatars/design.md)). Go owns the names and the default. |
| `screen.js` | `createScreen(...)`: the agent computer's screen pane, stream, control and divider (section 3.14, [103](../103-agent-computer-split-view/design.md)). |
| `settings.html`, `settings.js` | The Settings window (section 3.17). `settings.js` has its own `api` helper and the same `non-mac` class rule. |
| `style.css` | Shared by both pages: tokens, layout, components, dark mode. |
| `icons/harness/*.svg`, `README.md` | Eight harness marks and their sources. |
| `vendor/mermaid.min.js`, `README.md` | Vendored Mermaid 12.2.0. |

Service methods called by the UI, and where (contracts in [005](../005-desktop-service/design.md)):

| Method | Called from |
|---|---|
| `Status` | start; |
| `Agents` | `loadAgents` (start, after a move, in `revealAgent` when the agent is unknown) |
| `MoveAgent(ns, name, group)` | move menu |
| `Sessions(ns, name)` | `loadSessions` |
| `History(ns, name, sessionId)` | `openSession` |
| `DeleteSession(id)` | chat row delete |
| `Send(ns, name, sessionId, text)`, `Stop(messageId)` | composer, `stopTurn` |
| `AgentPanel(ns, name)` | agent panel, Schedules tab (upcoming and recent runs) |
| `SessionComputer(id)` | agent panel, Activity (chat sandbox row) |
| `CheckpointSession(ns, name, sessionId)`, `CloneSession(ns, name, sessionId, title)` | the sandbox row's Checkpoint and Clone chat buttons |
| `Library(ns, name)` | agent panel, Library |
| `SetPaused(id, paused)`, `RunNow(id)` | Schedules tab: the switch and Run now |
| `AvatarOptions`, `SetAvatar(ns, name, avatar)` | avatar picker ([102](../102-adk-agent-avatars/design.md)) |
| `Alerts`, `MarkRead(id)` | Alerts view, notification click |
| `Log(message)` | error hooks and start-up logging |
| `Settings`, `TestEndpoint(url)`, `SaveSettings(url)` | Settings window |
| `SaveAgentComputer(url, token)` | Settings window, agent computer form ([007](../007-agent-computer/design.md)) |
| `AgentComputerLink` | Not bound (a package function since 2026-11-15). Go calls it as a token check (`showComputer`), for the pop-out window and for `browser-agent-computer` ([007](../007-agent-computer/design.md)) |
| `AgentComputerTicket` | `screen.js` on every connect ([103](../103-agent-computer-split-view/design.md)) |
| `AgentComputerStatus`, `WakeAgentComputer`, `SleepAgentComputer` | the panel's agent computer card ([101](../101-agent-computer-in-substrate/design.md)) |

`Schedules`, `Executions` and `Markdown` are not called by the UI (`Markdown` is used in Go for history and streams).

Events: UI listens to `chat`, `alert`, `alerts`, `open-view`, `open-agent`, `open-session`, `settings`, `show-agent-computer`; the UI emits `open-settings` (gear, Settings-needed paths), `open-agent-computer` (the Settings window's "Open screen"), `popout-agent-computer` (the pane's ⧉ button) and `browser-agent-computer` (the panel's and the pane's ↗). Go listens to `open-settings`, `open-agent-computer`, `popout-agent-computer`, `browser-agent-computer`, `settings` (refresh tray agents) and `agents` (refresh tray agents). Go emits `alert`, `alerts` (from the Service), `settings`, `agents`, `chat` (Service), `open-view`, `open-agent`, `open-session`, `show-agent-computer`.

### 4.4 Go-side types (non-exported)

- `trayMenu{app, svc, watcher, show, tray, openSettings, openComputer, mu, agents}` owns the tray. `refreshAgents` calls `svc.Agents()` and rebuilds; `rebuild` reads `watcher.Unread()` and builds the menu on the UI thread.
- `groupAgents(agents) []agentGroup` buckets agents by `Group` (groups sorted by plain string order; agents by lower-cased display name, stable).

### 4.5 Platform differences

| | macOS | Windows | Linux |
|---|---|---|---|
| Webview | WKWebView | WebView2 | WebKitGTK 6.0 + GTK4 |
| Title bar | hidden inset, translucent backdrop | native | native |
| Page background | transparent (the window's vibrancy shows through) | `--bg` | `--bg` |
| Tray icon | template `tray.png`, count as label | `appicon.png` | `appicon.png` |
| Notifications | bundle with id `dev.dimetron.pibot` plus permission in System Settings | toast | D-Bus |

The Windows and Linux notification mechanisms are what the Wails v3.1.0 notifications service uses (inferred, not checked against the Wails source or run here).
| Build | cgo | cgo off | cgo in Docker |

### 4.6 Build and packaging

`Makefile` exports `CGO_ENABLED=1`. Targets:

| Target | What it does |
|---|---|
| `test` | `go vet ./...` then `go test -race ./...` |
| `build` | builds `bin/pibot-sync`, `bin/pibot-probe`, `bin/pibot` |
| `app` | after `build`: removes then creates `bin/pi-bot.app` (`Contents/MacOS`, `Contents/Resources`) and `bin/icons.iconset`; copies `bin/pibot` and `build/macos/Info.plist`; makes iconset sizes 16, 32, 128, 256, 512 and their `@2x` from `build/macos/appicon.png` with `sips`; `iconutil` writes `Contents/Resources/icons.icns`; `codesign --force --deep -s -` (ad hoc) |
| `run` | `app`, then `open bin/pi-bot.app` |
| `windows` | for `amd64` and `arm64`: `wails3@v3.1.0 generate syso` (icon `build/windows/icon.ico`, manifest `build/windows/wails.exe.manifest`, info `build/windows/info.json`) writes `cmd/pibot/rsrc_windows_<arch>.syso`; `GOOS=windows CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui"` writes `bin/windows-<arch>/pi-bot.exe`; the `.syso` is removed after each arch |
| `linux` | for `arm64` and `amd64`: `docker build --platform linux/<arch> -f build/linux/Dockerfile --output bin/linux-<arch> .` |
| `dist` | `app`, `windows`, `linux` |
| `sync-plan`, `skills`, `clean` | out of scope here (`bin/pibot-sync` dry run; `apm install --frozen`; `rm -rf bin`) |

- `Info.plist`: name and display name `pi-bot`, bundle id `dev.dimetron.pibot`, executable `pibot`, icon file `icons`, package type `APPL`, version `0.1.0`, minimum macOS 13.0, high resolution capable, and `NSLocalNetworkUsageDescription` `pi-bot connects to your kagent server over Tailscale.`. Ad-hoc signing gives the binary a stable identity for the Local Network permission prompt.
- `build/windows/info.json`: version 0.1.0, product `pi-bot`, company `dimetron`, description `pi-bot: desktop client for the kagent agent team`, comments `Agents run in kagent on k3s; this is only a client.`, empty copyright.
- `build/windows/wails.exe.manifest`: assembly identity `dev.dimetron.pibot` version `0.1.0.0`, Common-Controls 6.0 dependency, per-monitor DPI awareness (`true/pm`, `permonitorv2,permonitor`), execution level `asInvoker`.
- `build/linux/Dockerfile`: stage 1 `golang:1.27.3-trixie` with `pkg-config gcc libc6-dev libgtk-4-dev libwebkitgtk-6.0-dev libx11-dev`, module download with a cache mount, copies only `cmd` and `internal`, `CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -o /out/pi-bot ./cmd/pibot`; stage 2 is `scratch` holding `/pi-bot`, `/pi-bot.desktop` and `/pi-bot.png` (the macOS icon). `--output` writes those three files to `bin/linux-<arch>/`.
- `build/linux/pi-bot.desktop`: `Exec=pi-bot`, `Icon=pi-bot`, categories `Utility;Network;`, `StartupWMClass=pi-bot`.
- `.dockerignore` excludes everything except `go.mod`, `go.sum`, `cmd/`, `internal/`, `build/`, so `backup/` never enters a Docker context.
- Embedded assets: `//go:embed frontend` (the whole directory, including the 5 MB Mermaid file), `tray.png` and `appicon.png` (in `cmd/pibot/`).

## 5. Failure modes

| Situation | Behaviour |
|---|---|
| kagent unreachable at start | Footer shows `Cannot reach kagent: <error>` in the error style; the agent list is not loaded. Fix by Settings, then Save (the `settings` event restarts the sequence). There is no automatic retry. |
| `Agents` fails | Toast with the error; the list stays as it was (empty at start). |
| Chat list or history fails | Failed bubble `Could not load chats: …` / empty history; toast from the guard. |
| `Send` fails | Failed bubble with the error; busy state cleared. |
| Stream event with `error` or `failed` | Failed bubble inserted before the working row; the turn ends when `done` arrives. |
| Switch agent during a turn | The turn is stopped first; events for an old agent are ignored (messageId check, and loads check the agent identity before applying). |
| Settings endpoint rejected | Error shown in the Settings result line; nothing switches. |
| Settings saved but unreachable | Warn line; endpoint is switched and the main window restarts its sequence and shows the connection error. |
| Notification permission denied | Logged once; alerts still appear in the Alerts tab and the tray count. |
| Mermaid script missing or invalid diagram | Block stays as code; logged. |
| `localStorage` unavailable | Defaults are used; no error. |
| Linux without a StatusNotifier host | The tray does not appear or is inert; the label is never set, so the app does not crash. Closing the window still hides it, so on such a desktop the window can only be reopened by launching the binary again (inferred from the code, not tested). |
| Alerts at launch | Runs that finished while the app was closed do not alert. The first poll only records existing runs (`internal/watch`). |
| Alert event for a tray not yet constructed | Ignored (nil-safe `refreshAlerts`). |

## 6. Security and privacy

- **Raw HTML:** agent Markdown is rendered in Go with goldmark with raw HTML omitted ([D3](../../docs/DESIGN.md)). The UI inserts `html` from Go only into agent bubbles, and inserts everything else (user text, tool arguments and results, errors, author names, chat names, agent descriptions, failure text) with `textContent` or text nodes. The one other `innerHTML` use is the Mermaid SVG after `securityLevel: "strict"` rendering.
- **Mermaid:** vendored, no network load, strict security level (labels sanitised, click handlers disabled), loaded on demand.
- **External links:** only `http(s)` URLs, opened in the system browser through `Browser.OpenURL`; nothing navigates inside the webview.
- **Secrets:** `KAGENT_TOKEN` is read from the environment and passed to the client, scoped to the startup and default hosts; it is not written to settings or logs. The settings file stores the endpoint URL and the agent computer URL and token (plain text, mode 0600; [005](../005-desktop-service/design.md), [007](../007-agent-computer/design.md)). The `Settings` view does not carry the token, and no bound method returns it: Go builds the viewer link itself for the pop-out window and the `↗` buttons (`browser-agent-computer`). The token can still land in the system browser's history when ↗ is used.
- **Images:** screenshots and Library images are shown only as `img` elements with a `data:` URL whose media type is `image/png`, `image/jpeg`, `image/gif` or `image/webp`; the URL is set as an attribute, not through `innerHTML`. Screenshots can show private content from the agent computer and are not stored by the UI.
- **Network:** all kagent traffic is `internal/kagent` to the configured endpoint. The UI makes no other network requests (assets are embedded, the Mermaid script is local). The endpoint must be on the tailnet; the controller's A2A port must not be exposed (AGENTS.md §4).
- **Personal data:** transcripts, alerts and summaries are shown but not stored by the UI beyond the `localStorage` keys of section 3.21. Notifications show agent name, schedule name and an excerpt of the last reply on the lock screen and notification centre; this is the user's own data and follows OS notification privacy settings. Alerts exist in memory only. Specs and tests must not contain backup or transcript content (AGENTS.md §2).
- **Page logging:** `Service.Log` receives page errors and start-up status (the status JSON includes the user identity and URL); it does not receive message text.
- **Build context:** `.dockerignore` keeps `backup/` out of the Linux build; `make app` and `make windows` build from the working tree and do not copy `backup/`.
- Unsigned or ad-hoc-signed binaries: personal use only; no notarization.

## 7. Test plan

Existing automated tests in `cmd/pibot` (run by `make test` with `-race`; a direct `go test ./cmd/pibot/` needs `CGO_ENABLED=1`, which the Makefile exports, otherwise the Wails build guard fails the build):

- `TestEndpointPrecedence` (`endpoint_test.go`): default with no settings; saved setting wins over default; env wins over saved; flag wins over env; the returned source names (`default`, `settings`, `env`, `flag`).
- `TestGroupAgentsSortsGroupsAndNames` (`main_test.go`): groups are sorted, agents inside a group sorted by display name case-insensitively (`Claude, Codex, pi-go`; `BI, cfo, Sellboy`).

Tests that cover the Service and watcher are in [005](../005-desktop-service/design.md) and `internal/watch`.

Manual checks (each should be run against a cluster or a fake endpoint; recorded in the PR description):

1. Start with no settings: footer shows user and host; agent list grouped; AL plus one button per group; labels unique.
2. Group filter, search and pinned order; reopen the app and confirm the group is restored.
3. Right-click a managed agent: move to an existing and a new group; a non-managed agent shows the disabled item; Escape and outside click close the menu.
4. Open a chat, send a message with Markdown, a list and a code block: no flicker, selection kept, scroll sticks only near the bottom; Stop works; a tool call shows running then done.
5. Ask for a Mermaid diagram: zoom steps, Fit, Source toggle; an invalid diagram stays as code.
6. Delete a chat: first click arms, second click deletes, arming expires after 3 s.
7. Agent panel: the three tabs (the chosen one is restored after a restart), the sandbox row with Checkpoint and Clone chat, Library filters, panel open state persisted across restarts.
8. Schedules tab (pending in the rebuilt app, with the other 100/102/103 checks): the count, an expanded row's cron, prompt, Show all and Run now, switch pause/resume, recent runs opening their session; Alerts tab and badge; Mark all read.
8a. Avatars (pending): an ADK agent shows a mascot; Change avatar… from the context menu and from the panel avatar; Save, Reset to default; non-managed agents show the item disabled.
8b. Agent computer screen (pending): Open screen from the card, the tray and Settings; divider drag and arrow keys; Fill and Esc; Take control and ⌘⎋; ⧉ pop-out; ↗ browser.
8c. Message actions: Copy (Markdown source) and Replay.
9. Settings: Test, Save (bad URL rejected, good URL switches the main window), Use default, source note under `-url` and `PIBOT_KAGENT_URL`.
10. Close the main window: tray stays; `Open pi-bot` reopens. Tray: pinned, All agents submenus, Alerts count, Refresh, Agent computer… (opens the screen pane), Settings, Quit.
11. Notification (bundled app only): finish a run while the app is open; click opens the session and marks it read.
12. A chat with several tool calls: they fold into `Used N tools`; a screenshot result shows a preview below the group, a click enlarges it, Escape closes; the Library Media filter shows the screenshot thumbnail.
13. Per OS: `make app && open`, `make windows` (build only so far), `make linux`; run `make dist`.

Gaps (nothing tests them today):

- No JavaScript tests: group label algorithm, `morph`, zoom steps, `title`, day grouping, chat events, `transcriptNodes` and `updateGroup` (tool grouping and labels), `shotPreview` and the lightbox are untested. (The Go `chat.Title` they mirror is tested elsewhere.)
- No test that `Info.plist`, the syso inputs and the Dockerfile stay consistent with `main.go` names.
- Tray menu construction is not tested beyond `groupAgents`.
- Windows has never been run (docs/DESIGN.md §4 open question).

## 8. Rollout and rollback

- Rollout is local: `make app` builds `bin/pi-bot.app` (and `bin/pibot-sync`, `bin/pibot-probe`); copy or `make run`. No cluster change is involved. `make dist` produces all three OS outputs.
- Changing the endpoint at runtime goes through Settings; the app never changes cluster objects except what the user does explicitly: moving an agent to a group (label rewrite on pi-bot-owned Agent and AgentTemplate), pausing or resuming a schedule, triggering a run, deleting a chat. These are specified in [005](../005-desktop-service/design.md).
- Rollback: reinstall the previous build. Saved state is `settings.json` (the endpoint and the agent computer URL and token, in the user config directory under `pi-bot/`) and the `localStorage` keys of section 3.21; both are forward and backward compatible because unknown values fall back to defaults.
- Pause and group changes made from the app persist in the cluster ([D5](../../docs/DESIGN.md), [D9](../../docs/DESIGN.md)) and are not reverted by a rollback.

## 9. Open questions

Disagreements between code and docs (the code is documented above; docs not edited):

1. [`docs/DESIGN.md:180`](../../docs/DESIGN.md) and [`:206`](../../docs/DESIGN.md): the layout sketch and chat text describe a session dropdown with `[New][Delete]` in the chat header and "Delete applies to the selected conversation only" (`:247`). The code has a chats column with per-row two-click delete and a `New chat` button in that column ([`app.js:289-354`](../../cmd/pibot/frontend/app.js), [`index.html:31-38`](../../cmd/pibot/frontend/index.html)). AGENTS.md §8 describes the code correctly.
2. [`docs/DESIGN.md:107-111`](../../docs/DESIGN.md) (D8): "three hand-written files" and "three views". The frontend has `index.html`, `settings.html`, `settings.js`, `app.js`, `style.css` plus `icons/` and `vendor/`; the title lists three views, which matches the sidebar tabs but not the extra Settings window.
3. [`docs/DESIGN.md:215`](../../docs/DESIGN.md): Alerts "mark one or all read". The code has no separate mark-one control: a single alert is marked read only through its `Open` button ([`app.js:1126`](../../cmd/pibot/frontend/app.js)) or a notification click ([`app.js:1151`](../../cmd/pibot/frontend/app.js)).
4. [`docs/DESIGN.md:245-246`](../../docs/DESIGN.md): "Errors ... are also sent to the app log through `Service.Log`". The code logs only page-level errors, rejections, start-up status and Mermaid load failures ([`app.js:9-11`](../../cmd/pibot/frontend/app.js), [`:1162-1163`](../../cmd/pibot/frontend/app.js), [`:699`](../../cmd/pibot/frontend/app.js)); toasts and failed bubbles are not logged.
5. [`docs/ARCHITECTURE.md:53`](../../docs/ARCHITECTURE.md) and AGENTS.md §8 say the tray shows "the unread count"; the in-page badge does not read the count at start ([`app.js:1130-1146`](../../cmd/pibot/frontend/app.js), no initial call), only the tray does. After an app restart no alerts exist, so the difference shows only after a settings reload while unread alerts exist. Should the badge be loaded from the watcher at start and after a `settings` event (neither the handler nor `start()` resets or reads it)?
6. [`docs/DESIGN.md:193`](../../docs/DESIGN.md) and [`docs/ARCHITECTURE.md:132`](../../docs/ARCHITECTURE.md) describe the sidebar tabs and group buttons, but neither says the group button row stays visible on the Alerts tab ([`app.js:112`](../../cmd/pibot/frontend/app.js)); clicking a group there changes the filter but the Agents list is hidden.

Questions about the code itself (no change made):

7. Group button labels can collide in the fallback case (section 3.4, step 3). Is a collision acceptable with the current roster, or should the algorithm be extended? ([`app.js:135`](../../cmd/pibot/frontend/app.js))
8. `Refresh agents` in the tray updates only the tray's list ([`main.go:310`](../../cmd/pibot/main.go)), not the main window's list; the main window reloads agents only at start, after a move and after a settings change. Is that intended?
9. Resolved by [100](../100-schedules-in-agent-panel/brief.md): the sidebar Schedules tab and the tray item `Schedules` are gone, and this spec now describes the agent panel's Schedules tab.
10. Live tool groups have no author label, while stored ones take the author of their first tool message, because live `tool` events carry no author ([`app.js:988`](../../cmd/pibot/frontend/app.js) against [`app.js:746`](../../cmd/pibot/frontend/app.js)). Should the two match?
11. `shotPreview` takes an `author` argument and ignores it ([`app.js:786-789`](../../cmd/pibot/frontend/app.js)); the meta line always reads `Screenshot · <tool name>`.
12. After `SaveAgentComputer`, the Settings window refills the endpoint field from the saved view, discarding unsaved typing there ([`settings.js:19-26, 79-87`](../../cmd/pibot/frontend/settings.js)). Is that intended?
13. The CSS rule `.tool-msg` ([`style.css:345`](../../cmd/pibot/frontend/style.css)) is left over: no script creates that class any more.
14. Images are sent to the webview as base64 inline in `History` and `Library` results with no total cap (spec 003 open question 10, spec 005 behaviour list); the thumbnails are lazy-loaded but the data is already in memory.
