# Design

This file explains why pi-bot is built the way it is, and how the desktop app is
meant to look and behave. For what the parts are and how they connect, see
[ARCHITECTURE.md](ARCHITECTURE.md). Repo rules are in [AGENTS.md](../AGENTS.md).
Each decision below gives the choice, the reason, and what it costs.

## 1. Principles

1. **Agents live in the cluster.** Every agent, schedule and conversation is
   kagent state on `k3s`. Clients are disposable views on it, and the team keeps
   working when every client is closed.
2. **Git is the spec.** `deploy/roster.yaml` describes the team. The cluster is
   synced from it, never edited by hand into a state the file doesn't describe.
3. **Never surprise the cluster.**
   - Sync is a dry run by default. It never deletes, and never touches objects it didn't create.
   - Adopted agents are not modified.
   - Content inferred from the backup is created paused and marked as reconstructed.
4. **Small dependency surface.** Go stdlib first. Each extra module is a recorded
   decision (AGENTS.md §3). The frontend has no npm and no build step.
5. **Agent output is untrusted.** It is rendered as data, never as markup.

## 2. Decisions

### D1. The client talks gRPC-Web through a hand-written client

- **Choice:** `internal/grpcweb` (about 200 lines) does gRPC-Web framing over `net/http`
  and uses kagent's generated protos for the bodies.
- **Why:** The only route that reaches the cluster from a laptop is the Tailscale
  Service in front of the kagent UI nginx, and that nginx passes gRPC-Web but
  answers native gRPC with a 502. kagent's own UI uses the same route, so it is
  the supported one. A small client avoids pulling in grpc-go and Connect.
- **Cost:**
  - We own the framing code. It is covered by `httptest` tests for unary,
    streaming, trailers in the header block, errors in trailers after messages,
    and HTTP errors.
  - Protos are pinned to the controller version (`v1.0.0-alpha17`). Bump the two together.

### D2. Wails v3 for the desktop app, one codebase for three OSes

- **Choice:** Wails v3 (Go + the system webview), chosen by the user.
- **Why:** Go end to end, so the kagent client, chat mapping and Markdown
  renderer are shared with the CLIs and tested once. A native tray and notifications
  come with it, and the binary is small because it uses the OS webview.
- **Cost:**
  - Builds for macOS and Linux need cgo, and Linux builds run in Docker per architecture.
  - Each platform renders with a different engine (WebKit, Edge WebView2, WebKitGTK),
    so the CSS stays conservative.
  - Platform differences are kept to two places: `cmd/pibot/main.go` (tray icon, label)
    and the `non-mac` class in the frontend (title bar strip, opaque background).

### D3. Markdown is rendered in Go

- **Choice:** goldmark with GFM. Raw HTML is omitted. The webview receives finished HTML.
- **Why:** One renderer for history and live replies on every platform, and no
  JavaScript Markdown library to vendor. Omitting raw HTML means an agent, or a
  web page an agent quotes, cannot inject `<script>` or markup into the app.
- **Cost:** Each streamed update re-renders the whole reply. That's cheap at the sizes
  involved; see D7 for the effect on the DOM.

### D4. `chat` is a port of kagent-mobile's mapper

- **Choice:** `internal/chat` mirrors kagent-mobile's `A2AMapper` and history assembly.
  It covers:
  - artifacts preferred over history;
  - history ordered by task status time;
  - artifacts that repeat a history message de-duplicated;
  - `kagent.dev/a2a/author` as the speaker;
  - tool-call parts hidden.
- **Why:** The iOS and desktop clients then show the same conversation the same way,
  and the rules were already debugged against this controller.

### D5. Schedules are synced by name, and pausing belongs to the user

- **Choice:**
  - A schedule is matched by (agent, display name).
  - Create requests carry `request_id = pibot-<slug>-<name>`, so a retried create is idempotent.
  - Updates change only cron, time zone and prompt, never `paused`.
- **Why:** Schedules are rows in kagent's Postgres, not CRDs, so there is no
  `metadata.name` to own. Pausing and resuming is a day-to-day action from the app,
  and a re-sync must not undo it.

### D6. Notifications come from polling, not a push channel

- **Choice:** `watch.Watcher` polls executions every minute.
  - The first poll only records the runs that already exist.
  - Each new terminal execution becomes an in-memory alert, carrying an excerpt of the last reply.
- **Why:** kagent has no subscription API for scheduled runs. One poll per minute
  for 45 schedules is trivial load.
- **Cost:**
  - Up to a minute of delay.
  - Runs that finish while the app is closed don't notify. The Telegram channel
    (AGENTS.md §6) is the always-on path.

### D7. Streaming replies patch the DOM; they don't replace it

- **Choice:**
  - **Go:** holds back a trailing line that holds only Markdown markers, drops
    updates the UI already shows, and sends the exact text when the reply ends.
  - **Frontend:** applies the latest HTML once per animation frame by morphing the
    existing nodes.
- **Why:** Replacing `innerHTML` on every token rebuilt every block and made the
  text flicker. Half-written Markdown also briefly renders the wrong blocks.
  Measured: 388 node removals down to 1 for one reply. The full analysis is in
  the chat-flicker RCA.

### D8. The frontend is three hand-written files

- **Choice:** `index.html`, `style.css` and `app.js` (an ES module) are embedded with
  `go:embed`. They call Go through `/wails/runtime.js` (`Call.ByName`, `Events.On`).
- **Why:** The UI is small (three views), and a bundler would be the largest
  dependency in the repo. It follows the same exception as ai-ae-course's browser clients.
- **Cost:** No types in JS. Logic is kept in Go (`internal/desktop`) and tested there,
  so `app.js` only renders and forwards.

### D9. Sidebar groups use a label, not k8s namespaces

- **Choice:** `roster.yaml` `group:` becomes the label `pi-bot/group` on the Agent and
  AgentTemplate. The app groups and filters by it, and falls back to the namespace.
  All agents stay in `kagent`.
- **Why:** Real namespaces were the first ask. In kagent alpha17, though:
  - `Agent.harnessRef`, `Agent.egressPolicyRefs` and `Harness.workerPoolRef` carry
    no namespace, so every namespace would need its own Harness and its own Substrate
    WorkerPool (gVisor pods).
  - The existing tavily, exa and github RemoteMCPServers allow only same-namespace
    references. Each namespace would need copies of them, or edits to objects this
    repo doesn't own, and copies of their token Secrets.

  For six groups, that adds six worker pools and 18+ secret copies, just for a
  sidebar filter. A label costs nothing, keeps conversation history, and can be undone.
- **Moving:** right-click an agent, then "Move to group", and pick a group or type a
  new one. `kagent.SetGroup` rewrites the label on the Agent and AgentTemplate,
  keeping `resourceVersion` so a concurrent edit fails rather than being overwritten.
  Objects without `part-of=pi-bot` are refused, so the menu is disabled for them. As
  with `paused` (D5), the roster's `group:` is only the initial value, and
  `pibot-sync` keeps a group already set in the cluster.
- **Cost:**
  - Groups give no isolation: no RBAC or quota boundary. If isolation is ever needed,
    revisit with one `pi-bot` namespace.
  - Adopted agents can't carry the label, because this repo doesn't modify them, so they
    show under `kagent`.

### D10. Tool calls and diagrams look like kagent's chat

- **Choice:**
  - `internal/chat` maps `function_call` and `function_response` data parts to `Tool` entries, keyed by call id, for both live streams and stored history. The UI shows one card per call that moves from running to done or error.
  - ```` ```mermaid ```` blocks are drawn by a vendored Mermaid, loaded on first use with `securityLevel: "strict"`. Live replies are drawn only when the turn ends.
- **Why:** These match what the user sees in kagent's own UI for the same session. On the wire, every tool call and result is its own artifact (verified against the live stream), so a card can never be split across text.
- **Cost:**
  - A 5 MB vendored script, kept outside the start-up path.
  - Tool results are capped at 64 KB in the UI.

### D11. The endpoint is a setting, switched in place

- **Choice:** `kagent.Client` keeps its gRPC-Web connection behind an atomic pointer. `SetURL` swaps it, so the chat, the watcher and the tray, which all share that client, follow a saved change without a restart.
- **Why:** Tailscale hostnames change with the tailnet or the Service name. Editing a flag or an environment variable for a menu bar app is awkward.
- **Cost:** A flag or environment variable still wins at launch, and the Settings window says so.

### D12. The agent panel maps Grok's sidebar onto what kagent exposes

| Grok | PiBot | Source |
|---|---|---|
| Coding (PRs) | Schedules tab: Recent runs | `ListScheduledRunExecutions` |
| Upcoming (toggles) | Schedules tab (spec 100): cron in words, next run, pause/resume switch; expands to the raw cron, the prompt and Run now | `ListScheduledRuns`, `UpdateScheduledRun`, `TriggerScheduledRun` |
| Computer: asleep/awake | The open chat's Substrate actor state and sandbox ID; Checkpoint and Clone chat; runtime, model, tools, revision | `GetSession`, `CheckpointService`, Agent and AgentTemplate |
| Library: files, media | Links, files and media found in the 15 most recent chats | `ListTasks` |
| Voice chat | left out | no kagent counterpart |

- **Why:** The same at-a-glance view, built only from data kagent really has. Nothing is invented.
- **Cost:**
  - **No sleep/wake:** the controller returns Unimplemented for `SuspendSession` and `ResumeSession`.
  - **Library:** it can only show what chats mention, because there's no API for an agent's `/data` workspace. Its cost is one history read per chat, at most 15 chats, 4 at a time, loaded only when the tab is opened.

### D13. The agent computer is a Substrate sandbox behind a small proxy

- **Decision:** the shared desktop runs in a kagent sandbox (SandboxTemplate `mcp-desktop`) owned by `agent-computer-proxy`, which starts the desktop, routes to its port 8080 through atenet-router's CONNECT listener, and suspends it after 15 idle minutes. PiBot shows Awake / Asleep from the proxy's `/computer/status`. See [spec 101](../specs/101-agent-computer-in-substrate/design.md).
- **Why:** an always-on desktop holds 1 to 2 GB on a 15 GB board. kagent can't forward sandbox ports, and Substrate's router resumes suspended actors on request, so a router client is the smallest piece that gives wake-on-use.
- **Cost:**
  - One SPIFFE id in the router's allow-list, set by hand (Helm drift, AGENTS.md §4.2).
  - The desktop restarts after every wake (about 4 s), so Chromium tabs don't survive sleep; `/data` does, until the 24 h sandbox TTL.
  - This also answers D12's missing sleep/wake for the agent computer. Chats' own actors still have none.
  - PiBot shows the screen as a split pane it draws itself from a single-use ticket (spec 103), so the token never reaches the webview; the old window stays as Pop out. Go also opens the pop-out and the ↗ browser link itself, and `AgentComputerLink` isn't bound to the webview (2026-11-15).

### D14. ADK agents get mascots, stored as an Agent label

- **Decision:** agents on the managed ADK runtime show a mascot (10 shapes × 8 colours, two eyes) instead of the shared Google ADK mark. The choice is the `pi-bot/avatar` label on the Agent (`flower.orange`). With none, Go derives a stable default from `namespace/name` (`internal/mascot`) and sends the resolved value. See [spec 102](../specs/102-adk-agent-avatars/design.md).
- **Why:**
  - Twenty-two agents share one runtime, so the product mark tells them apart no better than a blank.
  - A label is shared by every device and survives a reinstall. It has to be a label: kagent's `UpdateAgent` copies only spec and labels, so an annotation could never change after create.
  - Writing only the Agent leaves the AgentTemplate alone, so saving doesn't prepare a new revision.
  - One Go implementation of the default keeps the frontend a pure renderer.
- **Cost:**
  - Two agents can get the same default; the user resolves that by picking.
  - Reordering or removing a shape or colour changes every agent's default (`TestDefault` pins it).
  - Like `group:`, the roster value is only the initial one. `pibot-sync` carries the cluster's value through every update.

## 3. Desktop app UX

### Layout

```text
┌──────────────┬──────────────────────────────────────────────┐
│ Agents│Alerts│ (avatar) Agent name           [session ▾][New][Delete] │
│ [search…]    │          description · harness              │
│[AL][DE][KA]… ├──────────────────────────────────────────────┤
│ DEV ──── 2   │                                              │
│ ● IA Arch…   │                                 user bubble ▶│
│ LEARN ── 3   │ ◀ author · time                              │
│ ● Alg Bot ★  │   agent bubble (Markdown)                    │
│ ● Prom AI …  │ ◌ Agent working… / status text               │
│ …            ├──────────────────────────────────────────────┤
│ user · host  │ [ message …                        ] [Send/Stop] │
└──────────────┴──────────────────────────────────────────────┘
```

- **Sidebar (260 px):** tabs for Agents and Alerts.
  - Below the search box, one two-letter button per group: `AL` for all, then `DE`,
    `KA`, `LE`, `MO`, `NE`, `OP`, `SO`. A label is the group's initials, or its first
    letter plus a later one, chosen so labels never collide. The full name and count
    are in the tooltip. The choice is remembered per viewer.
  - The list has one section per group. The separator shows the group name, a
    hairline rule and the agent count. Pinned agents (`pi-bot/pinned=true`) lead their
    group and are marked with ★. Search filters within the selected group. A dot
    shows Ready status.
  - Right-click an agent for "Move to group": the existing groups (the current one
    ticked), then a field for a new group name. Esc or a click outside closes it.
  - The footer shows the connected user and host, or the connection error.
- **Chat:**
  - One conversation at a time, picked from the session menu. **New** starts an empty
    conversation, created on first send.
  - Enter sends, Shift+Enter adds a new line. **Stop** replaces Send while a reply runs.
  - The transcript sticks to the bottom only while you're near it (80 px), so you can
    scroll up without being pulled back down.
- **Schedules:** per agent, in the agent panel's Schedules tab (spec 100), not in
  the sidebar. Each schedule shows cron in words, time zone, next run and an on/off
  switch, and expands to the raw cron, the prompt and Run now. Recent runs link to
  their session.
- **Alerts:** finished scheduled runs since launch, newest first, with an excerpt.
  You can open the session, and mark one or all read.
- **Opening an agent from outside the list** (tray, notification, a run's Open link) switches
  the sidebar to that agent's group, clears the search, then selects and scrolls to the
  agent. Selecting an agent clears the previous conversation at once, so the transcript
  never shows another agent's chat while sessions load. Late replies for an agent no
  longer selected are dropped.
- **Tray / menu bar:** Open, pinned agents, an "All agents" submenu with one submenu
  per group (every agent, sorted by name),
  Alerts (n new), Refresh and Quit. Closing the window hides it, and the app keeps
  running in the tray.

### Visual language

- **Colour.** System light and dark through `prefers-color-scheme`. Every colour is a
  CSS custom property on `:root`.
  - Accent is violet: `#7c4dff` light, `#9b7bff` dark. User bubbles use the accent; agent
    bubbles use the panel colour with a hairline border.
  - Status colours: ok `#2fb36b`, warn `#e0a100`, bad `#e5484d`.
- **Authors.** Each workflow node gets a stable hue from its name, `hsl(hash(name) 55% 50%)`,
  the same as kagent-mobile. A multi-agent reply then shows who said what.
- **Type.** 13 px/1.5 system UI fonts (SF on macOS, Segoe UI on Windows, `system-ui`
  on Linux). Code uses `ui-monospace` / SF Mono / Menlo at 12 px.
- **macOS look.** Hidden-inset title bar with a translucent backdrop: the sidebar
  and panel are translucent over the window's vibrancy. On other platforms the page is
  opaque (`--bg`), because their webviews have nothing behind them.

### Behaviour rules

- Agent replies render as Markdown. User text renders as plain text with line breaks kept.
- Links open in the system browser, never inside the app window.
- Errors show inline as a red bubble for a failed turn, or a toast for actions. They
  are also sent to the app log through `Service.Log`.
- Nothing destructive happens without an explicit click. Delete applies to the
  selected conversation only.
- Notifications carry agent, schedule and an excerpt only. Clicking one opens
  that session.

## 4. Open questions

- **Persisting files between scheduled runs** (`/data/...open-items.md`): each run is a
  fresh actor. The options are a git-backed store, kagent memory with pgvector, or one
  long-lived session per agent. See AGENTS.md §4.
- **Delivery channel:** Telegram per AGENTS.md §6, so results arrive while the desktop app is closed.
- **Signing:** macOS is ad-hoc signed, and Windows and Linux are unsigned. Fine for
  personal use; notarization would be needed to share the app.
- **Windows app:** built but not yet run on a Windows machine.
- **Claude coding agent:** runs on Ollama Cloud through a header-rewriting nginx
  (`deploy/claude-ollama-proxy.yaml`), because kagent alpha17 sends Anthropic keys only as
  `x-api-key`. Drop the proxy once kagent can send Bearer auth for a custom Anthropic
  `baseUrl`, or switch the ModelConfig to a real Anthropic key (AGENTS.md §5.0).
