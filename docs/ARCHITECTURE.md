# Architecture

pi-bot is a personal, always-on agent team. The agents run in **kagent** on the
home `k3s` box. **PiBot** is the desktop app for macOS, Windows and Linux that
you use to talk to them, watch their scheduled runs and organise them. Nothing
agent-side runs on the desktop: if PiBot is closed, agents and schedules keep
running.

This document covers PiBot's main flow. The two command-line tools in the repo
are not part of it; §7 explains why they exist. Cluster facts are in
[AGENTS.md §4](../AGENTS.md), and the reasons behind each choice are in [DESIGN.md](DESIGN.md).
State as of 2026-11-14.

## 1. Components

```mermaid
flowchart LR
  subgraph app["PiBot (Wails v3)"]
    ui["Webview UI<br/>agents · chats · tool cards<br/>schedules · alerts on agents · dashboards · settings"]
    svc["desktop.Service (Go)<br/>Markdown → HTML<br/>stream shaping"]
    watch["watch.Watcher<br/>polls finished runs"]
    tray["Tray + notifications"]
    client["kagent.Client<br/>gRPC-Web"]
    ui <-- "bound calls + events" --> svc
    svc --> client
    watch --> client
    watch --> tray
  end
  ts["Tailscale Service<br/>kagent.&lt;tailnet&gt;.ts.net"]
  subgraph k3s["k3s box"]
    nginx["kagent UI nginx<br/>/api → gRPC-Web"]
    ctrl["kagent controller<br/>agents · sessions · A2A · schedules"]
    pg[("Postgres<br/>sessions, tasks,<br/>scheduled runs")]
    sub["Agent Substrate<br/>one actor per session"]
    model["Models<br/>Ollama Cloud"]
    mcp["MCP tools<br/>tavily · exa · github · …"]
  end
  client -- "HTTPS, gRPC-Web" --> ts --> nginx --> ctrl
  ctrl --> pg
  ctrl --> sub
  sub --> model
  sub --> mcp
```

| Part | Responsibility |
|---|---|
| Webview UI (`cmd/pibot/frontend`) | Hand-written HTML, CSS and JS, with no build step. It only renders and forwards: every decision is in Go. |
| `desktop.Service` | The API the UI calls. It lists agents, chats and schedules; sends a message and streams the reply as events; renders Markdown with raw HTML removed; moves agents between groups; and holds the endpoint settings. |
| `chat` | Turns kagent's A2A messages into transcript entries and stream events: text, tool calls with their results, status. |
| `watch.Watcher` | Checks scheduled-run executions every minute. Each newly finished run becomes an alert and a desktop notification. |
| `kagent.Client` | A typed gRPC-Web client for the controller. Its endpoint can be switched while it's running (Settings). |
| Agent panel | Per-agent Activity (the chat's sandbox row: Substrate actor state, sandbox ID, checkpoint count, Checkpoint and Clone chat buttons; the agent computer card; runtime/model/tools), Schedules (upcoming with on/off switches, cron, prompt and Run now; recent runs; spec 100) and Library (links and files collected from recent chats). `desktop/panel.go`. |
| Mascots | ADK agents' avatars: `internal/mascot` owns the shape and colour lists, validation and the per-agent default; `kagent.Agents` sends the resolved `mascot`; `frontend/mascot.js` draws it; `Service.SetAvatar` writes the `pi-bot/avatar` label (D14, spec 102). |
| Tray | Pinned agents, every agent grouped and sorted by name, Agent computer… (opens the screen pane), Alerts with the unread count (opens the newest unread alert's agent at its Schedules tab, spec 112), Settings, Quit. Closing the window keeps the app running here. |

Agents live in the cluster:
- **The kagent controller** owns all the state: agents and templates, sessions and tasks, and scheduled runs.
- **Agent Substrate** runs each session as its own sandboxed actor.

## 2. Reaching kagent

PiBot calls `https://kagent.<tailnet>.ts.net/api/<package>.<Service>/<Method>`:
- That host is a Tailscale Service in front of the kagent UI's nginx.
- The nginx forwards **gRPC-Web** only (native gRPC gets a 502), so PiBot speaks gRPC-Web over plain HTTPS.
- **Background chats** (spec 115):
  - **Turns:** `desktop.runTask` follows each turn in its own goroutine. On a retryable error it reopens the stream: `kagent.Subscribe(taskID)` once the task is known, else the original call with the same message id, which kagent maps to the accepted task. The waits back off from 1 s to 30 s.
  - **Detach:** `Detach` / `DetachAll` cancel only the local stream.
  - **Attach:** `History` returns a `HistoryView` with the running task, which the UI attaches to with `Attach`.
  - **Caches:** `cache.go` keeps transcripts (validated by `ListSessions` `updatedAt`, dropped when a turn runs) and the agent list (30 s).
  - **Frontend:** keeps a `Map` of turns by session id; `state.turn` is the open chat's.
- The endpoint is a **profile** (spec 113), picked from the selector at the bottom left of the sidebar and managed in Settings.
  - Each profile has a name, a URL and a proxy: system, none, or a custom `http`, `https` or `socks5` proxy.
  - `desktop.Transport` turns the proxy into the `http.RoundTripper` that `kagent.Client.SetEndpoint` uses.
  - Mode `ssh` (spec 114): `internal/sshproxy` starts `/usr/bin/ssh -N -D 127.0.0.1:<free port> -o BatchMode=yes -o ExitOnForwardFailure=yes -- <host>` on first use, waits for the port, and sends requests through it as SOCKS5. It restarts a dead tunnel once per request and ends it on a switch or app quit. One tunnel per destination.
  - At launch, the first of these that's set wins: the `-url` flag, then `PIBOT_KAGENT_URL` (with `-proxy` / `PIBOT_KAGENT_PROXY`), then the active profile (`<config dir>/pi-bot/settings.json`), then the built-in default.
  - A switch calls `watch.Watcher.Reset`, so the old server's alerts are dropped and the new server's past runs are only seeded.

Auth is kagent's `insecure` mode, so every caller is `admin@kagent.dev`, and the
tailnet is the only boundary.

## 3. Main flows

### Chat turn

```mermaid
sequenceDiagram
  participant U as UI (webview)
  participant S as desktop.Service
  participant K as kagent controller
  participant A as Agent actor (Substrate)
  U->>S: Send(agent, chat, text)
  opt new chat
    S->>K: CreateSession(name = first 20 chars of text)
  end
  S-->>U: chatId, messageId (returns at once)
  S->>K: SendStreamingMessage (A2A, contextId = chat, A2A-Extensions: kagent HITL)
  K->>A: run turn
  loop until completed / failed / input-required
    A-->>K: text chunks, tool calls, tool results
    K-->>S: StreamResponse
    S-->>U: "chat" event: tool card update or rendered HTML
  end
  opt input-required with a HITL payload (spec 109)
    U->>S: Respond(chat, taskId, approvals or answers)
    S->>K: SendStreamingMessage (taskId, extensions + metadata payload)
    K-->>S: the resumed turn, streamed as above
  end
  U->>U: draw Mermaid diagrams, refresh chat list
```

1. Selecting an agent clears the conversation area at once. It then loads that agent's chats (newest first, grouped Today / Yesterday / Older) and opens the newest one.
2. On Send, `desktop.Service` creates a session if the chat is new and starts streaming.
3. `chat.Map` turns each stream message into events:
   - Text becomes a delta for one reply bubble.
   - A tool call or tool result becomes a `tool` event keyed by call id. The UI shows one card per call: running, then done or error.
   - An `INPUT_REQUIRED` status becomes an `input-required` event. With kagent's HITL extension (requested on every A2A call, `A2A-Extensions: https://kagent.dev/extensions/hitl/v1`) it carries a `chat.Pause`: tool calls to allow or deny, or `ask_user` questions. The UI shows a card, and `desktop.Service.Respond` answers on the same task (`kagent.Client.Respond`). History re-creates a still-pending pause, because kagent stores the payload with the task (spec 109).
4. For text, Go keeps the reply's full text and holds back a line that is still only a Markdown marker. It skips repeats, then renders HTML.
5. The UI patches only the changed DOM nodes, at most once per frame. That is the fix for the flicker; see the flicker RCA.
6. When the turn ends, ```` ```mermaid ```` blocks are drawn as diagrams, and the chat list picks up the chat's name and time.
7. Stop cancels the task on the server (`CancelTask`) and closes the stream.
8. Each turn is also appended locally, raw (before step 4's de-duplication), to `~/.pi-bot/agent/sessions/<session id>/events.jsonl`, with a `meta.json` beside it (`internal/sessionlog`, spec 111). Tool image data is replaced by its size. A write error never affects the turn.

Opening a stored chat replays the same mapping over `ListTasks`. Tool calls are
paired with their results by call id, and unnamed chats get a title from their
first message.

### Scheduled run → notification

```mermaid
sequenceDiagram
  participant W as watch.Watcher
  participant K as kagent controller
  participant T as Tray / OS notifications
  participant U as UI
  loop every minute
    W->>K: ListScheduledRuns, ListScheduledRunExecutions
    K-->>W: executions
  end
  Note over W: first poll only records existing runs
  W->>K: ListTasks(run's session), last agent reply as excerpt
  W->>T: notification + unread count
  T->>U: click: switch to the agent's group, open that session
```

Alerts live in memory, so a restart starts clean. Runs that finish while PiBot
is closed don't notify; the Telegram channel (AGENTS.md §6) is meant to cover that.

### Groups, schedules and settings

- **Groups.** An agent's group is its `pi-bot/group` label, or its namespace when it has none.
  - The two-letter buttons filter the sidebar, and the tray's "All agents" menu uses the same groups.
  - Right-click → "Move to group" relabels the Agent and its AgentTemplate. Agents pi-bot didn't create are refused.
  - Opening an agent from the tray, a notification or a run's link switches to its group first.
- **Schedules.** In each agent's panel (Schedules tab, spec 100): pause and resume, run now, the cron and prompt, and the recent runs, each linking to its session. This uses `ScheduledRunService`.
- **Settings.** Test connects to an endpoint without switching to it.
  - Save stores the endpoint and switches the shared client in place. Chat, the watcher and the tray all follow, and the UI reloads.
  - Use default goes back to the built-in endpoint.
- **Chat ratings** (spec 105). 👍 / 👎 in the panel's Activity tab goes to Langfuse, not kagent: `internal/feedback` posts one `user_feedback` score per session (`POST /api/public/scores`, BOOLEAN, id `pibot-chat-feedback-<session id>`) with the agent, harness, model, revision and the failed reply's error and ref. Langfuse groups kagent's traces into the same session only if the collector copies `gen_ai.conversation.id` to `session.id` (spec 105 §5.4).

## 3a. How an agent talks to Substrate and the cluster

PiBot talks to kagent from outside the cluster. Agents talk from inside: each
chat runs as an **actor** in a gVisor sandbox on Substrate's `kagent-default`
worker pool, and every byte it sends goes through Substrate's egress gateway.

```mermaid
flowchart LR
  subgraph sandbox["Actor sandbox (one per chat, gVisor)"]
    agent["Agent runtime<br/>ADK · Claude Code · Codex · pi-go"]
    dns["DNS relay<br/>resolves only policy hosts"]
    tun["atunnel<br/>mTLS CONNECT, actor identity"]
    agent --> dns
    agent -- "every TCP connection" --> tun
  end
  subgraph ate["ate-system"]
    gw["atenet-egress (agentgateway)<br/>enforces the actor's EgressPolicies<br/>HTTPS MITM, header injection"]
    cred["k8s-credential-provider<br/>Secrets in namespace kagent"]
  end
  subgraph kagentns["namespace kagent"]
    api["kagent-controller :8083/mcp<br/>MCP kagent-api: sandboxes,<br/>sessions, checkpoints"]
    tools["kagent-tools :8084/mcp<br/>MCP kagent-tool-server: k8s, helm,<br/>istio, cilium, prometheus, shell"]
    proxy["claude-ollama-proxy :8080"]
  end
  k8s["Kubernetes API<br/>(cluster CA)"]
  net["Internet origins<br/>ollama.com, github.com,<br/>dl.k8s.io, tavily, …"]
  tun --> gw
  gw -- "http, in-cluster" --> api
  gw -- "http, in-cluster" --> tools
  gw -- "http, in-cluster" --> proxy
  gw -- "https, public CA verified" --> net
  gw -. "https to a private CA: fails" .-> k8s
  gw <-- "credential for header" --> cred
  tools -- "ServiceAccount kagent-tools<br/>(cluster-admin)" --> k8s
  api --> sub[("Substrate API<br/>actors, sandboxes, snapshots")]
```

**What an agent can reach is decided by egress, not by the network.**
- **DNS:** the sandbox's DNS relay answers only for hostnames in the agent's EgressPolicies (`Agent.spec.egressPolicyRefs`, plus origins kagent adds itself: the model `baseUrl` and, for the managed harness, its MCP servers). Everything else is NXDOMAIN.
- **TCP:** every connection leaves through `atunnel` to the gateway, which checks the actor's identity and policy.
- **BYO harnesses** such as pi-go must be granted their MCP servers' origins explicitly (`kagent-mcp-egress`).

Every tool of both servers, with what it does and whether it changes state:
[TOOLS.md](TOOLS.md).

In PiBot, tool calls fold into collapsed groups, and screenshots a tool returns show as
previews in the chat and as Media in the agent panel's Library. An agent's panel
opens the agent computer's live screen as a split pane beside the chat (spec
103). desktop-gw forbids framing, so PiBot draws the screen itself: Go trades the
token saved in Settings for a single-use ticket, and the webview opens
`/ws/screen` with it. **Pop out** still opens the viewer page in a separate
window. The pane has no clipboard: Copy, Paste and Paste password (spec 104)
were removed on 2026-11-15.

**Talking to Substrate** happens through the controller's MCP server
`kagent-api` (`http://kagent-controller.kagent.svc.cluster.local:8083/mcp`), not
the Substrate API directly. Its tools (`list_sandboxes`, `create_sandbox`,
`start_sandbox_process`, `read_sandbox_file`, `write_sandbox_file`,
`list_sessions`, `fork_session`, `create_session_checkpoint`, …) run with the
controller's rights, and kagent records what they do. An agent gets them by
listing the server in its AgentTemplate's `tools`. pi-go has them; it listed
sandboxes in a smoke test.
- **Claude uses Substrate as its skills environment.** It creates a sandbox from the pi-bot `skills` SandboxTemplate (Python 3.13, pip, git, curl; GitHub, developer downloads and PyPI/npm egress), runs commands and moves files there, and deletes it afterwards.
- **Verified:** it pip-installed a package, then fetched from dl.k8s.io, get.helm.sh and PyPI through the inspecting gateway.
- **Requirements:** sandboxes need kagent's `sandboxes.guestImage` to be digest-pinned, which was set on 2026-11-14 (AGENTS.md §4.2).

**Talking to Kubernetes** happens the same way, through MCP `kagent-tool-server`
(`kagent-tools:8084`). It runs as ServiceAccount `kagent-tools`, which is
**cluster-admin** in the default chart, and its tools include `shell`,
`k8s_delete_resource` and `helm_uninstall`. pi-go has it; it listed the
`ate-system` pods in a smoke test.
- **Calling the API server directly doesn't work.** The gateway intercepts HTTPS and verifies upstream certificates against public roots only, and the API server presents a cluster-CA certificate.
- **For raw `kubectl`, use a read-only path instead:** an in-cluster `kubectl proxy` Deployment under a `view`-bound ServiceAccount, reached over `http://`. The agent downloads `kubectl` itself from `https://dl.k8s.io` (`coding-downloads-egress`).

**Credentials never enter the sandbox.**
- **How injection works:** an EgressPolicy destination with `authentication` makes the gateway replace a header (for example `Authorization`). The value comes from a Secret through `k8s-credential-provider`, which may read only namespace `kagent`, or from an actor JWT the gateway mints. The agent sends a placeholder.
- **Model keys** are injected the same way, which is why the provider type decides the header: Anthropic uses `x-api-key`, OpenAI uses `Bearer`. That's also why Claude on Ollama Cloud needs `claude-ollama-proxy`.

**The agent computer** (`mcp-desktop`), the shared Chromium desktop agents
drive over MCP, has its own section: [3b](#3b-agent-computer-mcp-desktop).

Grants in use (2026-11-14): `github-egress` (GitHub + Copilot MCP with token),
`linear-egress`, `coding-downloads-egress` (`dl.k8s.io`, GitHub release assets:
claude, codex, pi-go) and `kagent-mcp-egress` (the two MCP servers: pi-go). The
recipes and the gateway details are in the `kagent-substrate-config` skill
(`.claude/skills/kagent-substrate-config/references/substrate.md`).

## 3b. Agent computer (MCP desktop)

One shared Linux desktop with Chromium that agents drive over MCP and people
watch or take over. Sources: the demo in `tmp/mcp-desktop-demo` (desktop-gw,
`start-desktop.sh`, the cursor theme, `agent-computer-proxy/`) and
`deploy/agent-computer.yaml`. Specs: [007](../specs/007-agent-computer/design.md),
[101](../specs/101-agent-computer-in-substrate/design.md).

```mermaid
flowchart LR
  subgraph clients["Clients"]
    agents["Agents<br/>claude · codex · pi-go"]
    people["People<br/>PiBot pane · tailnet viewer"]
  end
  subgraph cluster["kagent namespace"]
    svc["Service mcp-desktop :8080"]
    proxy["agent-computer-proxy<br/>lifecycle · site lists · /computer/*"]
    cm["ConfigMap agent-computer-sites<br/>allow-*.txt · deny-*.txt"]
    ep["EgressPolicy<br/>agent-computer-web-egress"]
  end
  subgraph substrate["Substrate"]
    router["atenet-router :8444"]
    subgraph sb["Sandbox agent-computer (SandboxTemplate mcp-desktop, gVisor)"]
      gw["desktop-gw :8080<br/>/mcp · / · /ws/screen · /ws/shell · /ticket"]
      cua["cua-driver mcp<br/>(one per MCP session)"]
      x["Xvfb + openbox + Chromium<br/>DevTools on 127.0.0.1:9222"]
    end
    egress["egress gateway<br/>(re-signs TLS)"]
  end
  web["youtube.com, github.com, …"]
  agents -- "MCP + Bearer (injected)" --> svc
  people -- "Tailscale Ingress agent-computer" --> svc
  svc --> proxy
  proxy -- "mTLS CONNECT<br/>ate-target-actor" --> router --> gw
  gw -- stdio --> cua --> x
  proxy -. "kagent-api MCP:<br/>create/suspend/resume,<br/>start_sandbox_process,<br/>write_sandbox_file" .-> sb
  cm --> proxy
  proxy -- "server-side apply" --> ep
  ep -.-> egress
  x -- HTTPS --> egress --> web
```

**Inside the sandbox** (`start-desktop.sh`, started by the proxy through
`start_sandbox_process` because kagent replaces the image entrypoint):
- **Desktop:** Xvfb (1280×800), openbox and Chromium with DevTools on loopback only.
- **desktop-gw** is the sandbox's only listener (:8080):
  - `/mcp` bridges each MCP session (at most 4, idle 30 min) to its own `cua-driver mcp` process (67 tools: windows, input, screenshots, `browser_*` over DevTools with `--grant existing-profile`).
  - `/` serves the viewer page; `/ticket` swaps the token for a single-use ticket; `/ws/screen` streams JPEG frames and takes input.
  - `/ws/shell` ([spec 118](../specs/118-agent-computer-shell/design.md), `shell.go`, `pty_linux.go`) runs `bash -l` on a PTY as the desktop user: binary messages are terminal bytes, text messages JSON resize/hello/exit. It takes only tickets from `POST /ticket?scope=shell` (screen tickets, including the MCP viewer app's, never open it), at most 4 at once; closing the socket sends SIGHUP to the shell's group. `GW_SHELL=0` or view-only turns it off.
  - Every route except `/healthz` requires the token from Secret `mcp-desktop-auth`.
- **Agent cursor:** cua-driver draws one overlay cursor per MCP session where the agent acts, without moving the real pointer.
  - The image bakes in the theme `dev.pibot.cursor.plus`: a small red "+" with a white outline, its centre on the action point. `cursor-theme/main.go` writes the dotLottie source, and `cua-driver cursor-theme build` compiles it at image build.
  - Named cua-driver sessions (an agent's `session` argument) get the theme too: `start_session` gets `cursor_theme`, and any new session label is themed after its first call. The session-name badge is off (`cursor.badges: off`).
  - cua-driver picks themes per session, so desktop-gw calls `set_agent_cursor_theme` (`GW_CURSOR_THEME`, reduced motion on, so the mark doesn't turn along its path) when each session initializes.

**Lifecycle** (`agent-computer-proxy`, one replica):
- **Create:** it finds or creates the sandbox `agent-computer` (TTL 24 h, recreated before it ends) and starts the desktop when `/healthz` doesn't answer.
- **Route:** it tunnels each request to desktop-gw through atenet-router (actor `kagent/session-<sandbox id>`), which resumes a suspended actor first. The router admits the proxy's SPIFFE id (AGENTS.md §4.2).
- **Sleep and wake:** after 15 idle minutes (no request, no open screen stream) it suspends the sandbox. The next MCP call or viewer request wakes it in about 4 s.
- **What survives a sleep:** the desktop processes restart; files in `/data` (the Chromium profile) stay until the sandbox TTL ends.
- `/computer/status|wake|sleep` (Bearer token) feed PiBot's Awake / Asleep card.

**Sign-ins** ([spec 108](../specs/108-agent-computer-sign-ins/design.md)):
- **PiBot** (`internal/browsercookies`, `internal/desktop/signins.go`) reads the ticked sites' cookies from the Mac's Chrome profile. It copies the SQLite store first, and the key comes from the Keychain item "Chrome Safe Storage". It posts them to desktop-gw's `POST /cookies` in batches. The webview sees only site names and counts.
- **desktop-gw** (`cookies.go`) sets them in Chromium over loopback DevTools (`Storage.setCookies` on the browser target).
  - `GET /cookies/domains` returns counts only.
  - `DELETE /cookies?domain=` re-sets the matching cookies already expired.
- **At TTL, agent-computer-proxy** (`handoff.go`) copies all cookies from the old sandbox to the new one before deleting the old one.
  - It uses `GET /cookies/export`, guarded by a per-sandbox token the proxy passes as `GW_COOKIE_EXPORT_TOKEN` and keeps only in memory.
  - The proxy answers 404 to that route from outside.

**Web access and site policy.** A sandbox's traffic leaves only through
Substrate's egress gateway. The gateway ends TLS itself and re-signs it with its
own CA, and it rejects `CONNECT` from sandboxes (verified 2026-11-14:
"CONNECT egress is not supported"), so a forward proxy of our own isn't
possible. kagent emits only `https` (intercepting) rules; Substrate's
`tls_passthrough` isn't reachable through an EgressPolicy. Hence:
- **Chromium flags the gateway needs** (found 2026-11-14):
  - `--disable-quic`: HTTP/3 is UDP, and the gateway carries TCP only, so Cloudflare and Google sites failed with ERR_QUIC_PROTOCOL_ERROR.
  - `EncryptedClientHello` disabled: ECH hides the hostname behind `cloudflare-ech.com`, and the gateway allows TLS by hostname. kagent.dev was refused.
  - `UseDnsHttpsSvcb` disabled: DNS HTTPS-record address hints bypass the sandbox DNS relay, and the gateway admits only addresses the relay resolved.
- **Memory:** kagent sandboxes are killed over `sandboxes.memory` (1 GiB, controller-wide), and Chromium on heavy pages crossed it.
  - Renderers are capped at 3, and the JS heap at 384 MB.
  - A killed sandbox shows as CRASHED in Substrate but READY in kagent. The proxy replaces it after 3 failed starts, or at once when kagent reports a failure.
- **Waiting for pages:** after navigation and input tools (`browser_navigate`, `click`, `press_key`, …), desktop-gw waits until the screen stops changing before it answers: 0.8 s still, at most 2 to 10 s per tool, with 0.4 % of pixels allowed to keep moving. The agent's next look shows the loaded page (`settle.go`, `GW_SETTLE=0` turns it off).
- **Trust:** `start-desktop.sh` imports the gateway CA (`$SSL_CERT_FILE`) into Chromium's NSS database on every start (`certutil` from `libnss3-tools`).
- **One list, two enforcement points:** the proxy rereads ConfigMap `agent-computer-sites` every 30 s.
  - **Allow lists** (`allow-*.txt`) are enforced at the network: the proxy server-side-applies them as the origins of EgressPolicy `agent-computer-web-egress` (RBAC: get and patch on that name only). A domain becomes `https://d` and `https://*.d`, and kagent wildcards cover one label.
  - **Deny lists** (`deny-*.txt`, plain or hosts-file format, up to 1,000 entries) are enforced in Chromium: they become its managed `URLBlocklist`. The proxy writes `/data/workspace/chromium-policy.json` (`write_sandbox_file` writes only under `/data/workspace`), and the image links `/etc/chromium/policies/managed/agent-computer.json` to it.
- **Today's list:** YouTube, Google, GitHub, X, LinkedIn, kagent.dev and ate.dev with their asset hosts. Anything else is blocked by the gateway (DNS doesn't resolve it).

**How clients reach it:**

| Client | Path | Credential |
|---|---|---|
| claude, codex | RemoteMCPServer `mcp-desktop` → Service `mcp-desktop` | `headersFrom` Secret `mcp-desktop-auth` |
| pi-go (BYO) | same URL | gateway injects it (EgressPolicy `mcp-desktop-egress`) |
| PiBot | screen pane: ticket from Go, then `/ws/screen`; Terminal view: shell ticket, then `/ws/shell` (spec 118); status card: `/computer/*` | token in the 0600 settings file |
| Browser on the tailnet | `https://agent-computer.example.ts.net/#token=…` | token in the URL fragment, swapped for a ticket |

**Images** are built on k3s and pushed to `localhost:5001/pi-bot/`:
- `mcp-desktop` (cua variant + NSS tools + cursor theme + policy link);
- `agent-computer-proxy`.

The SandboxTemplate and the Deployment pin them by digest. The demo's
`deploy/` still renders the ghcr.io image; the live template was patched
to the local one.

## 3c. Knowledge store (knowledge-mcp, spec 106, alpha1)

`mcp-servers/knowledge-mcp` gives agents durable files, memory and search
across sessions. It is a plain Deployment in `kagent` with a PVC, not a
Substrate sandbox.

```text
agent actor ──MCP /mcp, Authorization: Bearer <actor JWT, aud knowledge-mcp>──▶ knowledge-mcp :8080
   (gateway injects the JWT: RemoteMCPServer knowledge actorJwt;          ├─ verify JWT (idp.ate-system.svc JWKS, servicedns trust bundle)
    EgressPolicy knowledge-mcp-egress allows the origin)                  ├─ actor session-<id> → GetSession → Agent → slug
                                                                          ├─ vault: OKF bundle on PVC knowledge-data (/vault)
                                                                          ├─ index: QMD store .index/knowledge.db (FTS5 + vectors + graph)
                                                                          └─ embeddings ──HTTPS──▶ Service agentgateway (Tailscale egress)
                                                                               ──tailnet──▶ mac-studio…:4000 agentgateway ──▶ Ollama
```

- Writes go only to `agents/<caller>/` and `wiki/`; any agent reads
  everything. The caller comes from the token, never from arguments.
- Search falls back to keyword + graph when embeddings are down (the Mac
  Studio asleep, Tailscale down, no key Secret).
- alpha1 has no backup: the PVC is the only copy.
- Consumers: pi-go (tool `knowledge` on its AgentTemplate, `knowledge-mcp-egress`
  on its Agent). Substrate injects the actor JWT for its BYO harness too.
- Operations, the embeddings key and troubleshooting:
  `mcp-servers/knowledge-mcp/README.md`.

## 4. kagent API used by PiBot

All calls are gRPC-Web. Bodies are the generated protos from
`github.com/kagent-dev/kagent/go` (pinned to `v1.0.0-alpha17`) and `a2a-go/v2`.

| Service | Methods | For |
|---|---|---|
| `kagent.api.v1.SystemService` | `GetCurrentUser`; `GetSubstrateSummary`, `ListSubstrateActors`, `ListSubstrateWorkers` | connection status, Settings → Test; Dashboards → Substrate (spec 112) |
| `kagent.api.v1.HarnessService` | `ListHarnesses` (runtime, workload image) | harness icons as agent avatars |
| `kagent.api.v1.AgentService` | `ListAgents`, `GetAgent`, `UpdateAgent` | agent list, move to group |
| `kagent.api.v1.AgentTemplateService` | `ListAgentTemplates`, `GetAgentTemplate`, `UpdateAgentTemplate` | descriptions, move to group |
| `kagent.api.v1.SessionService` | `ListSessions`, `CreateSession`, `DeleteSession`, `GetSession`, `UpdateSessionName` | chat list, panel's Computer state and sandbox ID, naming clones |
| `kagent.api.v1.CheckpointService` | `CreateCheckpoint`, `GetCheckpoint`, `ListCheckpoints`, `ForkSession` | panel's Checkpoint and Clone chat |
| `kagent.api.v1.ScheduledRunService` | `ListScheduledRuns`, `GetScheduledRun` + `UpdateScheduledRun` (pause/resume), `TriggerScheduledRun`, `ListScheduledRunExecutions` | agent panel Schedules tab, watcher |
| `lf.a2a.v1.A2AService` (tenant `ns/name`, `contextId` = chat) | `SendStreamingMessage`, `ListTasks`, `CancelTask` | chat, history, stop, alert excerpts |

## 5. Code map

```text
cmd/pibot         the PiBot app: windows, tray, notifications, settings window; embeds frontend/
  frontend/       index.html, app.js, dashboards.js, settings.html, settings.js, style.css; vendor/mermaid.min.js; icons/
internal/desktop  the service the UI calls (chat streaming, Markdown, groups, settings, Substrate dashboard)
internal/chat     A2A → transcript entries, stream events, tool calls, chat titles
internal/watch    finished-run alerts
internal/kagent   gRPC-Web client for kagent (switchable endpoint)
internal/grpcweb  gRPC-Web framing over net/http
internal/settings settings.json in the user config dir
internal/cronphrase cron -> "Weekdays at 11:00" for the agent panel
internal/feedback chat ratings as Langfuse session scores
internal/sessionlog local per-session turn logs (spec 111)

cmd/pibot-sync, cmd/pibot-probe, internal/roster, deploy/   tools outside the app (§7)
build/            per-OS packaging: macos/, windows/, linux/
```

Dependencies point one way: `cmd/pibot → desktop | watch → kagent → grpcweb`
(and `→ chat`). `desktop` doesn't import Wails, so it is tested with fakes. Only
`cmd/pibot` knows about windows, trays and notifications.

## 6. Platforms

| | macOS | Windows | Linux |
|---|---|---|---|
| Webview | WKWebView | WebView2 (Edge). Preinstalled on Windows 11; Windows 10 may need the Evergreen runtime. | WebKitGTK 6.0 + GTK4 (≥ 4.14) |
| Build | `make app`: cgo, `.app` bundle, ad-hoc signed | `make windows`: cross-compiled with cgo off; the `.syso` carries the icon, version and DPI manifest | `make linux`: cgo in Debian 13 in Docker, arm64 native, amd64 emulated |
| Output | `bin/pi-bot.app` | `bin/windows-{amd64,arm64}/pi-bot.exe` | `bin/linux-{arm64,amd64}/pi-bot` + `.desktop` + icon |
| Runtime deps | none | WebView2 runtime | `libgtk-4-1`, `libwebkitgtk-6.0-4` |
| Tray | menu bar, template icon, unread count as label | notification area, colour icon, count in tooltip | StatusNotifierItem (KDE, or GNOME with the AppIndicator extension), count in tooltip. `SetLabel` isn't called: Wails v3.1.0 crashes in it when no host is running. |
| Title bar | hidden-inset; the page draws a 44 px drag strip | native | native |
| Notifications | needs the bundle and permission in System Settings | toast | D-Bus |

Verified on 2026-11-14:
- **Linux arm64**, under Xvfb in Docker against the live cluster: agents, groups, chats, streaming, tool cards, Mermaid and Settings all worked.
- **macOS:** runs and connects (checked through the app log).
- **Windows:** builds only, not run.

## 7. Outside the main flow: `pibot-sync` and `pibot-probe`

PiBot doesn't depend on either tool at runtime. They exist for jobs the app
deliberately doesn't do.

**`pibot-sync` creates the team.**
- **The gap:** PiBot reads agents and chats with them, but never creates agents or schedules.
- **Where the team is defined:** `deploy/roster.yaml` in git: 27 agents with their prompts, tools and groups, and 44 schedules, rebuilt from the Grok backup.
- **Why a tool is needed:** something has to turn that file into cluster objects reproducibly. Agents could be applied with `kubectl`, but **schedules are not CRDs**; they exist only behind kagent's `ScheduledRunService` API. So one tool drives both through the API.
- **Safety rules:**
  - A dry-run diff by default.
  - It never deletes, and never touches objects without the pi-bot label.
  - It never undoes a pause or a group move made in the app.
  - A second run is a no-op.
- **When to run it:** only when the roster changes, never as part of daily use.
- **Why not in PiBot:** keeping it out keeps the app read-mostly, and keeps every cluster change reviewable as a diff.

**`pibot-probe` is the operator's diagnostic.**
- **Reachability:** it lists agents and schedules to prove the API is reachable without the GUI.
- **`-ask <agent>`:** smoke-tests one agent from the terminal.
- **`-trace`:** prints every raw stream event with its timing. It found the cause of the chat flicker and the pi-go v0.4.0 `text/plain` rejection.

Both run from a terminal, usually through an SSH tunnel to the controller:
`ssh -L 18083:127.0.0.1:18083 k3s 'kubectl -n kagent port-forward svc/kagent-controller 18083:8083'`,
then `-url http://127.0.0.1:18083`. The tunnel is needed because on macOS, a freshly built binary
started from a sandboxed shell can't reach tailnet addresses, while the signed app can.

## 8. Security boundaries

- **Untrusted agent output.**
  - Markdown is rendered in Go with raw HTML removed.
  - Tool arguments and results are inserted as text.
  - Mermaid runs in its strict mode.
  - Links open in the system browser.
- **No secrets in the repo.** Connector and model keys live in cluster `Secret`s created out of band. `KAGENT_TOKEN` is read from the environment only, and the app sends it only to the startup and default kagent hosts (`kagent.NewScoped`), never to a URL typed into Settings. The settings file holds the endpoint, the agent computer URL and token, and the Langfuse host and keys, mode 0600 in a 0700 directory; no webview call returns the token or the Langfuse secret key, which goes only to the configured Langfuse host over https.
- **Personal data.** `backup/` is git-ignored, and `.dockerignore` keeps it out of the Linux build context. A chat rating sends Langfuse Cloud only the comment and the error text the user saw; Langfuse already gets full traces from the cluster.
- **Cluster writes from PiBot** are limited to:
  - chats (create and delete);
  - schedules (pause, resume, run now);
  - the `pi-bot/group` label on pi-bot's own agents.

  Everything else goes through `pibot-sync`.
