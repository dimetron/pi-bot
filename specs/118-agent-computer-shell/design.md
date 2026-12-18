# 118 Agent computer shell (phase 1) and terminal sandbox (phase 2)

Status: Phase 1 Approved and deployed; phase 2 (§9) Approved by the user 2026-11-17 (authz: atespace policy if Substrate allows it, else bootstrap owner, diff first; TTL 1 day default, 7 days max; people only). First draft (Workspaces tab + kagent `WriteProcessInput` patch) approved, then re-scoped the same day: phase 1 "lets add it to the existing mcp-desktop" (a shell in the agent computer through desktop-gw, no kagent change); phase 2 "low level substrate UI terminal as separate sandbox" (§9, outline only, needs its own approval of details before code).
Updated: 2026-11-17
Code: `tmp/mcp-desktop-demo/desktop-gw` (`shell.go`, `pty_linux.go`, `pty_other.go`, `tickets.go`, `mcpapp.go`), `internal/desktop/computer.go` (`AgentComputerShellTicket`), `cmd/pibot/frontend/terminal.js`, `screen.js`, `app.js`, `index.html`, `style.css`, `vendor/ghostty-web.js`
Builds on: [101 agent computer in Substrate](../101-agent-computer-in-substrate/design.md), [103 split view](../103-agent-computer-split-view/design.md), [brief](brief.md)

## 1. Context and problem

See [brief.md](brief.md). People can watch and drive the agent computer's
desktop from PiBot (spec 103), but there is no shell: to look at files,
processes or logs in it they have to find a terminal on the remote desktop by
mouse, if the image has one. kagent's sandbox API can't host an interactive
shell (it doesn't proxy `WriteProcessInput`), but the agent computer has its
own gateway, desktop-gw, which we own and which already serves an
authenticated WebSocket (`/ws/screen`) through agent-computer-proxy (a plain
`httputil.ReverseProxy`, so WebSocket upgrades pass) and the Tailscale Ingress.

## 2. Goals and non-goals

Goals (phase 1):

- An interactive terminal into the agent computer from PiBot: a real PTY
  (echo, line editing, colours, Ctrl-C, Tab, `vim`, `top`) with live resize.
- Same credentials and path as the screen: the saved token stays in Go, the
  webview gets a single-use ticket.
- No change to kagent, Substrate, Helm or the router. Only the mcp-desktop
  image and PiBot change.

Non-goals (phase 1): shells in other sandboxes or agent sessions (phase 2,
§9), file transfer, several terminals per window, keeping a shell across the
computer's sleep.

## 3. User-visible behaviour

- The screen pane's bar gets a **Screen | Terminal** switch. The agent
  computer card in the agent panel gets a **Terminal** button next to Open
  screen. `/terminal` in the composer opens it.
- **Terminal view:** a ghostty-web terminal filling the pane's stage, focused
  on open. Status in the bar: Connecting… / Waking the computer… / Live ·
  `cols×rows` / Exited (code) / Not connected.
  - Every key goes to the shell except ⌘ shortcuts: ⌘C copies the selection,
    ⌘V pastes, ⌘K clears the screen, other ⌘ keys stay with PiBot.
  - Resizing the pane, Fill or the window resizes the remote terminal.
  - The shell keeps running while the pane shows Screen. Closing the pane (×)
    ends it (SIGHUP to its process group).
  - When the shell exits or the connection drops (sleep, sandbox replaced,
    network), the terminal prints `[exited N]` or `[disconnected]` and offers
    **New shell**. No automatic reconnect: a new connection is a new shell,
    and reconnecting silently would hide that the old state is gone.
- While the terminal is shown, the screen stream is paused (as when the window
  is hidden), so it doesn't spend bandwidth.
- A desktop-gw without the shell answers 404 or refuses the ticket: the
  terminal says "This agent computer image has no shell yet".
- The shell runs as the desktop user (uid 65532), `bash -l` in `$HOME`
  (`/data`), `TERM=xterm-256color`, with the desktop's `DISPLAY`. The image adds
  curl, kubectl, Helm and pi-go (user's request, 2026-11-17; `Dockerfile.overlay`, pinned and
  checksum-verified). Network reach is the agent computer's site allow-list. It is the
  machine the agents use: commands affect what they see.

## 4. Design

### 4.1 desktop-gw: `GET /ws/shell`

- **Tickets with a scope.** `POST /ticket` (Bearer token) keeps issuing screen
  tickets. `POST /ticket?scope=shell` issues a ticket marked `shell` and says
  so in the reply (`"scope":"shell"`), so PiBot can tell an older gateway,
  which ignores the scope, before it opens a socket. `/ws/shell`
  redeems only shell tickets, so a screen ticket, including those the MCP
  viewer app (`mcpapp.go`) hands to MCP hosts, never opens a shell. Shell
  tickets are refused (403) when the gateway runs view-only (`GW_VIEW_ONLY=1`)
  or the shell is off (`GW_SHELL=0`; default on). `/ws/shell` also accepts the
  Bearer token itself, for CLI tools.
- **Query:** `ticket`, `cols`, `rows` (1..1000, default 80×24).
- **Process:** `bash -l` (`sh -l` if bash is missing) on a new PTY in its own
  session (`Setsid`, `Setctty`), cwd `$HOME`. Environment: desktop-gw's minus
  every `GW_*` variable (tokens), plus `TERM=xterm-256color`,
  `COLORTERM=truecolor`.
- **PTY** (`pty_linux.go`, stdlib `syscall` only): open `/dev/ptmx`,
  `TIOCSPTLCK` 0, `TIOCGPTN`, open `/dev/pts/N`; `TIOCSWINSZ` for the size,
  which also makes the kernel signal SIGWINCH to the foreground group.
  `pty_other.go` returns "shell needs Linux", so desktop-gw still builds and
  tests on macOS.
- **Wire protocol** (one WebSocket per shell):
  - client → server, binary: bytes for the PTY (keys, paste).
  - client → server, text: `{"t":"resize","cols":C,"rows":R}`.
  - server → client, text: `{"t":"hello","cols":C,"rows":R}` first, and
    `{"t":"exit","code":N}` last, then a normal close.
  - server → client, binary: PTY output.
- **Limits:** at most 4 shells at once (503 beyond); 64 KiB read limit per
  message; output in chunks of up to 32 KiB with a 10 s write timeout (a
  stalled viewer ends the shell instead of blocking it).
- **End:** WebSocket closed → SIGHUP to the process group, SIGKILL after 2 s.
  Shell exited → exit message, close. The PTY master is closed after the
  process is reaped.
- **Sleep:** agent-computer-proxy only suspends with no request in flight, so
  an open shell keeps the computer awake like an open screen. Suspend or
  sandbox replacement ends the shell.
- Logged: shell start and end, exit code, duration. Never the content.

### 4.2 PiBot Go: `AgentComputerShellTicket`

`internal/desktop/computer.go`: the body of `AgentComputerTicket` becomes a
helper taking the scope; `AgentComputerShellTicket()` returns
`{wsUrl: …/ws/shell, ticket, control}`. Same saved URL and token, same wake
behaviour. The token never crosses the Wails bridge.

### 4.3 PiBot frontend

- `terminal.js` (`createTerminal`): imports `vendor/ghostty-web.js` on first
  use (`init()`, `Terminal`, `FitAddon`), connects with a fresh shell ticket,
  `onData` → binary send (UTF-8), output → `write`, `FitAddon` +
  `ResizeObserver` → resize message (debounced 100 ms, only on change),
  exit/close → message line and New shell.
- `screen.js`: the pane gets a mode (`screen` | `terminal`); the stage holds
  the canvas and the terminal host; Terminal pauses the screen stream, Screen
  resumes it. `open({mode})` serves the card button and `/terminal`. Take
  control and sign-in sync are hidden in Terminal mode.
- **Vendored dependency** (approved): [ghostty-web](https://github.com/coder/ghostty-web)
  0.4.0 (MIT, Coder), the file dimetron/pi-go vendors in
  `internal/webserver/static/vendor/`: one ESM file with its wasm inlined
  (~680 KB), plus `ghostty-web.LICENSE`; provenance and SHA-256 in
  `vendor/README.md`, recorded in AGENTS.md §3. A Go test checks the embedded
  bundle exports `init`, `Terminal` and `FitAddon` and still inlines its wasm.
  The webview sets no CSP, so the inline wasm loads.

### 4.4 Failure modes

| Case | Behaviour |
|---|---|
| Old desktop-gw (no `/ws/shell`, `/ticket` ignores `scope`) | 404, or 401 because a screen ticket isn't a shell ticket → "no shell yet". |
| View-only gateway or `GW_SHELL=0` | `POST /ticket?scope=shell` → 403 → "The shell is turned off on this agent computer". |
| More than 4 shells | 503 → "Too many shells open on the agent computer". |
| Computer asleep | The ticket request wakes it, "Waking the computer…". |
| Drop, sleep, sandbox replaced | `[disconnected]`, New shell. |
| ghostty-web fails to load | Message in the stage; Screen still works. |

## 5. Security and privacy

- Whoever holds the agent computer token can already drive the desktop,
  keyboard included, so a shell adds no new party; it makes "run a command as
  the desktop user" one step instead of several. Proxy and Ingress stay
  tailnet-only.
- Shell tickets are separate from screen tickets, so MCP hosts that receive
  viewer tickets get no shell.
- `GW_*` variables (gateway token, cookie export token) are removed from the
  shell's environment. `/data/gw-token` stays readable by the desktop user, as
  it already is to anything the agents run.
- Terminal content is not logged, not written to PiBot's session logs
  (spec 111), not sent to Langfuse.

## 6. Test plan

- desktop-gw unit tests (`httptest`, any OS): ticket scopes (screen ticket
  refused on `/ws/shell`; shell ticket refused when view-only or `GW_SHELL=0`),
  query bounds, the 4-shell limit, the session loop against a fake PTY (bytes
  both ways, resize reaches the PTY, exit message, closing the WebSocket hangs
  up), environment scrubbing.
- desktop-gw Linux test (`pty_linux_test.go`): a real PTY runs `stty size`;
  a resize changes it. Run in a Linux container or on k3s.
- PiBot: `AgentComputerShellTicket` against `httptest` (scope sent, ws URL,
  errors); the vendor bundle test; `make test`.
- Cluster smoke test with the rebuilt image: Terminal in the app, `ls /data`,
  `top` and resize, Ctrl-C a `sleep 100`, ⌘V, close the pane and see the
  process gone (`ps` from a new shell), sleep → `[disconnected]`.

## 7. Rollout and rollback (live cluster, AGENTS.md §7)

1. Build `mcp-desktop` for `linux/arm64` on k3s (context `/tmp/mcpd`, as for
   `cua-clip`), tag `shell`, push to `localhost:5001`, note the digest.
2. Back up the SandboxTemplate (`/tmp/mcp-desktop-st.before-shell.yaml` on
   k3s), show `kubectl diff` for the new digest, apply after your OK.
3. The running sandbox keeps the old image until agent-computer-proxy
   replaces it near its 24 h TTL. Using it at once means deleting the sandbox
   (the proxy makes a new one; `/data` and the Chromium profile are lost,
   spec 108 re-syncs sign-ins), only with your OK.
4. Update AGENTS.md §3 (ghostty-web), §5.0 (image) and §8 (app), and
   docs/ARCHITECTURE.md §3b.

Rollback: apply the backed-up SandboxTemplate. PiBot then shows "no shell
yet"; nothing else changes.

## 8. Open questions

None for phase 1.

## 9. Phase 2 (Draft, 2026-11-17): Workspaces, started directly in Substrate

Direction from the user (2026-11-17): "low level substrate UI terminal as
separate sandbox", "now add proper sandboxed ENV similar to AX", "in UI -
Chats | Dashboards | Workspaces", "Allows to start Sandbox directly in
Substrate". Status of this section: **Approved 2026-11-17**; open questions answered in §9.8.

### 9.1 What a workspace is

A workspace is a Substrate **actor** that PiBot starts itself, the way google/ax
starts task actors (`tmp/ax/internal/substrate/client.go`), not a kagent
sandbox. It has a shell, a durable `/data`, tools, an AX-like environment and
its own egress policy, and sleeps when idle.

| Substrate object | Ours |
|---|---|
| Atespace | `pibot` (created once) |
| ActorTemplate | `pibot/workspace`: one container `guest`, image `localhost:5001/pi-bot/workspace@sha256:…`, command `shell-gw`, wakeup probe `GET /readyz :8080`, volumes: `data` (DurableDir at `/data`) and `egress-trust-bundle` (SystemInfo trust bundles `egress-mitm.ate.dev` + `system-roots.ate.dev`, as AX mounts them), snapshot fidelity VOLUMES to `s3://ate-snapshots/pibot-workspace`, 2 CPU / 3 GiB |
| Actor | `pibot/ws-<name>` per workspace (DNS-1123 name chosen in the app) |
| Actor EgressPolicy | per workspace, from a preset (§9.4) |

### 9.2 AX-like environment (workspace image, and the agent computer too)

AX sets these for task commands (`tmp/ax/runner/env.go`, `runner.go`); kagent
already sets the trust-bundle variables in its sandboxes
(`/run/kagent/egress/trust-bundle.pem`), a workspace sets them itself:

- **Identity:** a passwd/group entry `agent` for uid/gid 65532 with home
  `/data` and shell bash (today the prompt says "I have no name!"); `USER` and
  `LOGNAME`.
- **Paths:** `HOME=/data`; the shell starts in `/data/workspace`, created on
  first start; `/data` survives suspend and resume.
- **Trust:** `SSL_CERT_FILE`, `CURL_CA_BUNDLE`, `REQUESTS_CA_BUNDLE`,
  `NODE_EXTRA_CA_CERTS`, `GIT_SSL_CAINFO`, `AWS_CA_BUNDLE` → the mounted egress
  trust bundle.
- **git never prompts:** `GIT_TERMINAL_PROMPT=0`, `GIT_ASKPASS` → a placeholder
  that prints a dummy password, because the egress gateway injects real
  credentials (as in AX).
- **Workspace metadata:** `/run/pibot/workspace.json` (name, actor, template,
  image, created, repos) and `PIBOT_WORKSPACE=<name>`, rewritten on every
  start, like AX's `/run/ax`.
- **Tools:** bash, git, openssh-client, curl, jq, less, vim-tiny, ca-certificates,
  python3, kubectl v1.35.10, Helm v4.3.1, pi-go 0.4.2 (pinned, checksums as in
  `Dockerfile.overlay`).
- The agent computer image gets the same identity, paths, git settings and
  extra tools through `Dockerfile.overlay`.

### 9.3 Setup at creation (AX `WorkspaceSetup`, reduced)

The New workspace form takes optional **git repositories** (cloned into
`/data/workspace/<repo>`) and **setup commands** (run once, in order, in
`/data/workspace`). Their output streams into the first terminal, and a failure
leaves the workspace up with the failure shown. No snapshot pre-warm, skills or
inline files in this phase.

### 9.4 Egress presets

Each workspace gets an actor EgressPolicy from a preset picked in the form:
**Dev** (default): GitHub, package registries, developer downloads (the
origins of `github-egress`, `package-registries-egress`,
`coding-downloads-egress`); **Web**: the agent computer's site allow-list;
**None**. Credential injection (for example the GitHub token for `git clone`
of private repos) only if Substrate's actor EgressPolicy supports it, to be
checked in step 1; otherwise public repos only.

### 9.5 workspace service (extends agent-computer-proxy)

agent-computer-proxy already holds what this needs: a podidentity
certificate, the atenet-router allow-list entry, the CONNECT tunnel, idle
sleep, and the Tailscale URL with its token. It grows a Substrate API client
(`api.ate-system.svc:443`, ServiceAccount token with audience
`api.ate-system.svc`, servicedns CA) and a `/workspaces` API, Bearer token
as for `/computer/*`:

- `GET /workspaces`, `POST /workspaces` (name, ttl, preset, repos, commands),
  `POST /workspaces/<name>/suspend|resume`, `DELETE /workspaces/<name>`.
- `POST /workspaces/<name>/ticket` and `GET /workspaces/<name>/ws/shell`,
  forwarded through the router tunnel to `shell-gw` (resumes a suspended
  actor first).
- Idle sleep per workspace (no open shell for 15 min → SuspendActor). An
  explicit TTL (default 1 day, max 7 days) deletes it; 0 keeps it until deleted.

`shell-gw` is phase 1's `/ws/shell` code built as its own small binary (no
X11), plus `/readyz` and the setup runner.

### 9.6 PiBot UI

- Sidebar tabs **Chats | Dashboards | Workspaces**. The tab switches the main
  area only, like Dashboards.
- **List:** the agent computer first (from `/computer/status`, Open terminal and
  Open screen), then workspaces: name, state (Running, Asleep, Starting,
  Failed), preset, repos, age, expires; Open terminal, Sleep / Wake, Delete
  (two clicks). Refreshed every 10 s while visible.
- **New workspace:** name, TTL, egress preset, repos, setup commands.
- **Terminal:** opens in the main area, one tab per shell, several per
  workspace, using `terminal.js` from phase 1. A terminal tab survives
  switching to Chats.
- Desktop service: `Workspaces`, `CreateWorkspace`, `SuspendWorkspace`,
  `ResumeWorkspace`, `DeleteWorkspace`, `WorkspaceShellTicket`, with the same
  saved agent computer URL and token.

### 9.7 Cluster changes (each with a diff and your OK)

1. **Substrate authorization:** today only kagent's controller may create
   actors (`ate-api-server --authz-bootstrap-owners`). Add
   `spiffe://cluster.local/ns/kagent/sa/agent-computer-proxy` there (one
   argument; Helm doesn't know, like the router allow-list), or, if the
   bootstrap owner can be used once to write an `AtespaceAccessPolicy` for
   `pibot`, do that instead (smaller grant; to check in step 1).
2. Atespace `pibot` and ActorTemplate `workspace`, created by the proxy.
3. Images `pi-bot/workspace` and a new `agent-computer-proxy`.
4. The proxy's ServiceAccount token projected with audience
   `api.ate-system.svc` (Deployment change in `deploy/agent-computer.yaml`).

Rollback: scale the new proxy back to the previous image, delete the `pibot`
atespace (its actors go with it), remove the owner argument.

### 9.8 Decisions (user, 2026-11-17)

1. Authorization: an atespace policy on `pibot` if Substrate allows it,
   else the bootstrap-owner argument; diff and OK first either way.
2. TTL: 1 day by default, 7 days at most.
3. People only in this phase; agents keep kagent sandboxes.
