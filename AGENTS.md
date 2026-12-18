# AGENTS.md — pi-bot

pi-bot is a desktop client and a set of small Go tools for a personal, always-on agent team that runs as declarative agents on [kagent](https://kagent.dev/) and Agent Substrate. The agents live in the cluster; this repo holds the app (`cmd/pibot`), the roster sync (`cmd/pibot-sync`), a probe, and the specs.

If `AGENTS.local.md` exists (git-ignored), read it too: it holds the private notes of one deployment (hosts, cluster state, the owner's agent roster). Nothing from it, and nothing from `backup/` or `deploy/`, goes into a commit, an issue or a PR.

## 1. Goal

Run a team of agents on kagent, each as an `AgentTemplate` + `Agent`, with:

- their routines as kagent scheduled runs (cron, time zone, prompt),
- their connectors (mail, calendar, GitHub, search, ...) as `RemoteMCPServer` + `EgressPolicy`,
- shared skills attached through `AgentTemplate.spec.skills`,
- a desktop app to chat with them, watch their runs and manage their schedules, and a chat channel for delivery (§6).

The team is described in a roster file (`examples/roster.yaml` shows the format) and applied with `pibot-sync`. The project started as a migration of a Grok Bot agent team; `cmd/grokbot-export` and `scripts/grok-bot-backup` are the exporters from that work.

## 2. Private data: `backup/` and `deploy/`

Both folders are git-ignored and stay on the owner's machine.

| Path | What it is |
|---|---|
| `backup/` | Exports of the original agents: prompts, settings, routines and chat transcripts. |
| `deploy/` | The owner's roster (`deploy/roster.yaml`, the default path of `pibot-sync`) and cluster manifests. |

Rules:

- **`backup/` is read-only.** Derived manifests go under `deploy/`.
- **Personal data.** Transcripts contain private mail, calendar, finance and travel details. Never commit them, and never paste transcript content into issues, PRs, specs or prompts sent to third-party services.
- **Reconstructed content is marked.** A prompt or schedule rebuilt from transcripts carries `reconstructed: true` in the roster and is confirmed by the owner before it is enabled. Never present it as the original.
- **No real hosts in the repo.** Docs, specs and tests use placeholders (`example.ts.net`, `100.64.0.10`, `admin@k3s`). Real host names, addresses and account names belong in `AGENTS.local.md`.

## 3. Language and tooling policy

- **Go only** for every CLI, controller, shim and test. No new Python or bash beyond trivial `Makefile` glue.
- **Every script an agent writes is Go, never Python.** That includes throwaway helpers during a session: data munging, backup parsing, API pokes, migration one-offs. Write a `package main` file and run it with `go run` (in the scratchpad for one-offs, or `cmd/<tool>/` if it stays). No `python3 -c`, no `.py` files, no Python in skills or specs. Small repo scripts live in `scripts/<name>/main.go` and are run with `go run ./scripts/<name>`; there is no Python left in the repo.
- Pinned versions: `google.golang.org/adk/v2 v2.7.1` and `go 1.27.3` (станом на 11/2026). Re-verify on pkg.go.dev before bumping, and bump every module in one change.
- Dependency budget: stdlib + `gopkg.in/yaml.v3` + `google.golang.org/adk/v2` (+ `genai`), plus the kagent Go API/client types when talking to the cluster. Anything else needs an explicit decision recorded in this file.
- Recorded dependency decisions (2026-11-14):
  - `github.com/kagent-dev/kagent/go` pinned to `v0.0.0-20261104170446-4a5c758598a9` (upstream main 76 commits after `v1.0.0-alpha17`, the closest public match to the controller build `alpha17-76-g285b0158` on k3s; inferred, since `285b0158` isn't upstream) for the generated `api/gen/kagent/api/v1` protos, plus `replace go.ate.dev/substrate => github.com/kagent-dev/substrate v1.0.0-rc2` (copied from kagent's own go.mod). Bumped 2026-11-16 (spec 112): the alpha17 pin decoded Substrate responses with the old schema and failed with "invalid UTF-8". Bump only together with the cluster.
  - `github.com/a2aproject/a2a-go/v2 v2.7.0` for the `lf.a2a.v1` protos (same version kagent uses).
  - `github.com/wailsapp/wails/v3 v3.1.0` for the Mac app (user's choice). Needs cgo, so the Makefile sets `CGO_ENABLED=1` for `cmd/pibot` only.
  - `github.com/yuin/goldmark` (GFM) to render agent Markdown in Go. Raw HTML is omitted, so agent output never injects markup into the webview.
  - Mermaid 12.2.0 (MIT), vendored as `cmd/pibot/frontend/vendor/mermaid.min.js` (a 5 MB single file, no npm), to draw ```` ```mermaid ```` blocks in replies like kagent's UI. It is loaded only when a reply contains a diagram and runs with `securityLevel: "strict"`. Its provenance and checksum are in `vendor/README.md`.
  - ghostty-web 0.4.0 (MIT, Coder; 2026-11-17, spec 118), vendored as `cmd/pibot/frontend/vendor/ghostty-web.js` (one ESM file, ~680 KB, wasm inlined; the same file dimetron/pi-go vendors), for the agent computer's Terminal view. Loaded only when a shell opens. Provenance and checksum in `vendor/README.md`; `go test ./cmd/pibot -run Ghostty` guards its exports.
  - `modernc.org/sqlite v1.60.1` (pure Go, no cgo; the version wiki-tools uses) in the root module, so `internal/browsercookies` can read the Mac's Chrome cookie store for agent computer sign-ins (spec 108). PBKDF2 and AES come from the stdlib.
  - [APM](https://github.com/microsoft/apm) (`apm` CLI 0.35.1, станом на 11/2026) for agent skills only, not a Go dependency. See §9.
- **cgo only for the desktop app.** `cmd/pibot` (Wails) is the one thing built with `CGO_ENABLED=1`. Every other CLI, internal package and script is pure Go and builds with `CGO_ENABLED=0`. Dependencies outside the UI must be pure-Go libraries, e.g. `modernc.org/sqlite`, not `mattn/go-sqlite3`. `make nocgo` (run by `make test`) builds them without cgo and fails if any of them pulls in a package with cgo files.
- Layout: thin `cmd/<tool>/main.go`, logic in domain-named `internal/<topic>/` packages (no `util`, `common`, `shared`). Tests are stdlib `testing` + `httptest`, next to the code.
- CLI surface with `flag`. Logic must be testable without a cluster: fake the kagent API with `httptest` or an interface fake.
- The web UI under `cmd/pibot/frontend/` is hand-written ES modules embedded with `go:embed`, no npm, no build step.

Layout:

```text
cmd/
  pibot/          # Wails v3 desktop app, macOS/Windows/Linux (window + tray + notifications); frontend/ is embedded
  pibot-sync/     # roster file -> AgentTemplate, Agent, ScheduledRun via the kagent API (dry run by default)
  pibot-probe/    # read-only connectivity check; -ask <agent> sends one smoke-test message
internal/
  grpcweb/        # minimal gRPC-Web client (unary + server streaming) over net/http
  kagent/         # kagent API client: agents, templates, sessions, A2A chat, schedules, executions
  chat/           # A2A protobuf -> transcript messages and stream events (port of kagent-mobile's A2AMapper)
  roster/         # load/validate roster.yaml, render CRs, plan + apply (never deletes, skips foreign objects)
  watch/          # polls schedule executions, raises alerts for newly finished runs
  desktop/        # Wails-bound service the frontend calls; no UI code
  settings/       # settings.json in the user config dir (kagent profiles + proxy, agent computer, Langfuse)
  mascot/         # ADK agent avatars: shape and colour lists, validation, the default per agent
  feedback/       # chat ratings (👍/👎) as Langfuse session scores (spec 105)
  sessionlog/     # every chat turn appended to ~/.pi-bot/agent/sessions/<id>/events.jsonl (spec 111)
  sshproxy/       # ssh -D tunnels used as SOCKS proxies for kagent profiles (spec 114)
examples/
  roster.yaml     # sample roster for pibot-sync (the owner's roster is deploy/roster.yaml, git-ignored)
build/macos/      # Info.plist + app icon (from kagent-mobile) for the .app bundle
build/windows/    # icon.ico, version info, DPI manifest -> .syso at build time
build/linux/      # Dockerfile (GTK4 + WebKitGTK 6.0, Debian 13) and .desktop entry
docs/             # ARCHITECTURE.md, DESIGN.md, TOOLS.md, rca/ (incident write-ups)
specs/            # one folder per feature: brief, design, plan (§9). Written before code, kept current after.
apm.yml           # agent skills (EGM, Superpowers, pstack, mattpocock, addyosmani); apm.lock.yaml pins commits
```

Commands: `make skills` (installs the pinned agent skills, §9), `make test` (runs `make nocgo`), `make app` (builds and ad-hoc signs `bin/pi-bot.app`), `make run`, `make dmg` (`bin/pi-bot.dmg`, ad-hoc signed, not notarized), `make windows` (amd64 + arm64, cross-compiled, no cgo), `make linux` (arm64 + amd64 in Docker), `make dist` (all three), `bin/pibot-sync [-only slug,...] [-apply]`, `bin/pibot-probe -ask <agent> [-trace]`, `go run ./scripts/context-ext-repos` (shallow-clones the reference repos — kagent, Substrate, agentgateway, Wails, a2a-go, … at the pinned tags — into `tmp/`).

Design docs: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) (components, API surface, flows, platform matrix), [docs/DESIGN.md](docs/DESIGN.md) (decisions and UX), [docs/rca/](docs/rca/) (incident write-ups). Update them in the same change as the code they describe.

## 4. Target runtime

Any Kubernetes cluster with kagent and Agent Substrate. The reference deployment is a single-node arm64 `kind` cluster reached over SSH as `k3s`, on a private tailnet; its details are in `AGENTS.local.md`. Specs and docs that say "k3s" mean that reference cluster.

**Write manifests against the CRDs actually installed** (`kubectl explain agenttemplate.spec`), not against the website. Do not upgrade kagent, Substrate or the cluster as a side effect of other work. Ask first.

API: all kagent objects are `api.kagent.dev/v1alpha3`. Kinds in use: `Agent`, `AgentTemplate`, `Harness`, `ModelConfig`, `RemoteMCPServer`, `EgressPolicy` (also `ModelProviderConfig`, `SandboxTemplate`).

Objects this repo creates carry the label `app.kubernetes.io/part-of: pi-bot`. Never delete or overwrite an object without it, and prune only by that label.

Key facts about kagent we depend on:

- Agent = `Agent` (`harnessRef`, `template.ref`, `egressPolicyRefs`) + `AgentTemplate` (`modelConfig`, `systemPrompt`/`systemPromptFrom`, `tools[].mcp` | `tools[].subAgent`, `skills`, `plugins`). Sub-agents nest only one level.
- **Schedules are not CRDs.** They live in kagent's Postgres, managed via UI or gRPC `kagent.api.v1.ScheduledRunService` (`CreateScheduledRun`, `UpdateScheduledRun`, `TriggerScheduledRun`, `ListScheduledRunExecutions`, ...). Fields: 5-field cron (no macros), IANA `time_zone`, `prompt` ≤ 32 KiB, `paused`, `execution_timeout` (default 900s). Each run is a fresh Session. `pibot-sync` keeps them in the roster, keyed by agent + schedule name. It never flips `paused` back, because pausing is done from the app.
- Long-term memory is `Harness.spec.kagent.memory` (needs an embedding ModelConfig and pgvector). Sessions idle-expire after 7 days by default.
- **Files do not persist across scheduled runs.** Each Session is its own Actor, so a file written to `/data` in one run is most likely not visible to the next. Agents that keep state use a knowledge store served over MCP (spec 106).
- A2A on the controller, port 8083: `POST /agents/{ns}/{name}`, card at `/.well-known/agent-card.json`, header `A2A-Version: 1.0` required. Auth defaults to insecure, so **never expose 8083 beyond the cluster or a private network**.
- The Claude adapter accepts only Anthropic, Bedrock or AnthropicVertexAI; Codex accepts only OpenAI (Responses) or Bedrock (kagent `v1.0.0-alpha17`, станом на 11/2026).

### 4.1 Reaching the API

- **Default:** `http://kagent-api.localhost:8080` (`kagent.DefaultURL`), a kagent API on this machine, e.g. a local kind cluster behind a gateway. The client calls gRPC-Web under `<url>/api/<pkg>.<Service>/<Method>`.
- **A remote cluster:** add a profile in the app's Settings (URL plus optional proxy or SSH host), or pass `-url` / `PIBOT_KAGENT_URL`. The kagent UI nginx forwards gRPC-Web but not native gRPC, hence `internal/grpcweb`. The controller also speaks gRPC-Web directly on 8083.
- **From scripts and agent sessions:** an SSH tunnel to the controller, then `-url http://127.0.0.1:18083`:
  `ssh -L 18083:127.0.0.1:18083 k3s 'kubectl -n kagent port-forward svc/kagent-controller 18083:8083'`
- macOS quirk: a freshly built, unsigned Go binary started from a sandboxed shell cannot dial tailnet (100.x) addresses, while curl can. The signed `.app` launched with `open` (or from Finder) works. If a CLI times out against a tailnet URL, use the tunnel.
- Identity in `insecure` auth mode: every caller is `admin@kagent.dev`.

## 5. Agent roster

The roster file lists the agents: slug (a DNS-1123 name), display name, group, tools, system prompt and schedules. `examples/roster.yaml` is a small sample; the owner's roster is `deploy/roster.yaml` (private, §2).

- The display name is kept in `metadata.annotations["pi-bot/display-name"]`.
- Groups are the label `pi-bot/group`; all agents stay in one namespace. Real namespaces were considered and rejected (docs/DESIGN.md D9).
- `adopt:` points a roster entry at an agent that already exists in the cluster; `pibot-sync` adds its schedules and leaves the agent alone.
- `harness:` and `modelConfig:` override the defaults per agent, e.g. for the coding agents on kagent's Claude Code and Codex runtimes.
- Connectors: for each one, find or run an MCP server, register a `RemoteMCPServer`, grant an `EgressPolicy`, and keep credentials in a `Secret` created out of band (`headersFrom`). **No tokens in git, ever.**
- Create reconstructed schedules with `paused: true` until the owner confirms them.
- User-facing rules for agent prompts: read-only unless the prompt says otherwise, never send, accept, decline or reply on the user's behalf, stay silent when nothing needs attention.

## 6. Channel

Use a transport-neutral model (Channel = transport/workspace/channel/thread, mapped to a kagent Session via A2A `contextId`). Telegram is first: one supergroup, one forum topic per agent, scheduled-run output posted to the agent's topic. The Telegram bot token lives in a cluster `Secret` only.

## 7. Working rules for agents in this repo

- **Cluster is shared and live.** Read freely (`kubectl get/describe/explain`, `helm list`). Before any `apply`, `delete`, `helm upgrade` or schedule change, show the diff (`kubectl diff`, `cmd/schedules --dry-run`) and get the user's OK, unless they already said to proceed for that change.
- Validate before apply: `kubectl apply --dry-run=server -f deploy/...`, and for Go: `go build ./... && go vet ./... && go test ./...`.
- One agent end to end before fan-out: template, agent, connectors, schedules and channel for one agent first, then the rest.
- Smoke test every new agent with `kagent agent invoke` and record the result in the PR description.
- Secrets: never print, commit or log them. Reference by `Secret` name only.
- Mark anything inferred as inferred (prompts, schedules, versions). Stamp versions «станом на <місяць/рік>».
- **Spec before code.** No feature, behaviour change or new component without an approved spec in `specs/` (§9). Bug fixes that restore specified behaviour need no spec, but an incident gets an RCA in `docs/rca/`.
- Commits and pushes only when asked. Branch off `main` first.
- **Work in a worktree, not in the main checkout.** Several agent sessions run in this repo at once (e.g. spec 107 next to app work), and they must not edit the same files or break each other's `make test`. Start each feature, spec or fix in its own git worktree under `.worktrees/` (git-ignored), on a branch off `main` named after the spec, e.g. `git worktree add .worktrees/112-admin-dashboards -b feat/112-admin-dashboards main`. Build, test and `make app` from inside the worktree. Leave the main checkout on `main` for merges. When the branch is merged, remove it with `git worktree remove .worktrees/<name>`. Cluster changes still follow the rules above: a worktree isolates files, not the live cluster.

## 8. Desktop app (`cmd/pibot`)

Wails v3 app, macOS first, also built for Windows and Linux (platform matrix in docs/ARCHITECTURE.md §6). Agents stay in kagent. The app is only a client over Tailscale (§4.1).

- **Agents + chat:** two-letter group buttons under the search box (`AL` = all) filter the list; groups come from the label `pi-bot/group` (`roster.yaml` `group:`), and agents without it (adopted and pre-existing ones) are grouped by namespace. The list is one section per group, the separator showing the group name and count; pinned agents (label `pi-bot/pinned=true`, marked ★) lead their group. Ready dot, search. Right-click an agent → "Move to group" relabels its Agent + AgentTemplate (existing group or a new DNS-1123 name); agents not labelled `part-of=pi-bot` show the menu disabled. Like `paused`, `roster.yaml` `group:` is only the initial value: once set in the cluster, `pibot-sync` keeps it. Pick or start a conversation, see streamed replies rendered as Markdown, and stop a running task. Workflow node names (`kagent.dev/a2a/author`) label replies, coloured by name the way kagent-mobile does.
- **Schedules:** per agent, in the agent panel's Schedules tab (spec 100): pause/resume, cron, prompt, run now, and recent runs, each linking to its session. There is no global Schedules view or tray item.
- **Alerts** (spec 112): no Alerts tab. An agent with unread alerts shows a badge on its sidebar row (red ● if an unread run failed or timed out, else the count); clicking it opens the agent's Schedules tab, which lists its alerts above Recent runs, unread first, with Mark read.
- **Dashboards** (spec 112, `frontend/dashboards.js`): a sidebar tab next to **Chats**; the tabs switch only the main area, and the agent list stays. Four pages, refreshed every 10 s while visible.
  - **Substrate:** an actor grid (one square per actor: running, resuming, suspending, asleep, crashed; a chat's square opens it), the atenet router line (the assigned actor that changed last), warm worker pod cards with CPU and memory of the node, and actors per template. Data: `desktop.Service.Substrate` (`GetSubstrateSummary`, `ListSubstrateActors`, `ListSubstrateWorkers`, cached 5 s). Actors join to agents by template name `<agent>-<12 hex>` (observed, not an API contract).
  - **Tools:** the agent selected in the sidebar (clicking one on Dashboards stays on Dashboards) in the middle, its RemoteMCPServers as icon tiles (`icons/mcp/`, simple-icons CC0) and sub-agents on a ring; while that agent's chat streams, a dot runs to the server being called and a failed call turns red. A Team card shows the orchestrator and its sub-agents, the speaking one lit.
  - **Cluster** and **Egress** wait for `pibot-observer` (phase 2).
- **Menu bar + notifications:** a tray item lists the agents, opens alerts, and shows the unread count. The tray's Alerts item opens the newest unread alert's agent at its Schedules tab. `internal/watch` polls executions every minute. A run that finishes while the app is open raises a macOS notification with the last reply as an excerpt; clicking it opens that session. Notifications need the bundled app (`make app`) and permission in System Settings → Notifications → pi-bot.
- Closing the window keeps the app in the menu bar; quit from the tray menu.
- Streaming replies: Go holds back marker-only trailing lines and drops repeated snapshots; the webview morphs the bubble DOM once per frame instead of replacing `innerHTML` (that replacement was the flicker). Keep both halves when touching chat rendering.
- **Chats:** a list beside the conversation, like kagent's UI: grouped Today / Yesterday / Older, with search and **New chat**. Delete takes two clicks, and the list can be hidden. New chats are named like kagent names them (first 20 characters of the first message + "..."), and unnamed ones get the same title from their first message.
- **Message actions:** hovering a message shows Copy (the reply's Markdown source, kept in `data-md` from history or the stream's `ChatUpdate.Markdown`) and, on your own messages, Replay, which sends the same text again (disabled while a reply streams). A turn that fails after it started shows **Retry** in its error bubble, which sends the message above it again (spec 110 J).
- **Thinking:** A2A thought parts (`kagent.dev/a2a/thought`, `adk_thought`) show as a muted block apart from the reply (`chat.Thought`, `Message.Thought`, `Event.Thought`). Live, it streams open in a capped box under a shimmering "Thinking…"; at the end of the turn it reads "Thought for Ns" and closes, unless you opened or closed it meanwhile. From history it reads "Thought", closed (spec 110). pi-go streams its live bash transcript as thoughts; the tool card carries the same call and output.
- **Approvals and questions** (spec 109): every A2A call requests kagent's HITL extension, so a pause arrives with a payload.
  - **Tool approval:** a card in the transcript, with Allow / Deny per call, an optional reason for a denial, and Send once all are decided. A single call is answered by Allow, or by Deny with its reason.
  - **Question** (`ask_user`): its choices as buttons, or a text field. A single free-text question is answered from the composer ("Answer: …").
  - The answer goes back on the same task (`desktop.Service.Respond`) and the resumed turn streams below the folded card ("Allowed read_file").
  - A chat still paused when reopened shows the card again.
  - A BYO harness without the extension (pi-go) still shows only text, with a note that PiBot can't answer it.
  - Approval needs `requireApproval` on an AgentTemplate tool binding; no pi-bot agent sets it yet.
- **Composer** (spec 110):
  - Text typed while a reply streams is queued (faded, "Not sent yet", ✕) and sent as one message when the turn ends. An open pause holds the queue.
  - `/` at the start opens commands: `/new`, `/schedules`, `/activity`, `/library`, `/computer`, `/terminal`, `/chats`.
  - A send that fails puts the text back.
  - Enter never sends while an input method is composing.
  - Auto-scroll pauses only when you scroll up or select text, and resumes near the bottom or on send.
  - An empty chat introduces the agent.
- **Tool-call groups and screenshots:**
  - Consecutive tool calls fold into one collapsed group (spec 110, after CopilotKit's work summary): "Working 4s · <tool> <summary>" while it grows, "Worked for 9s · 3 tools · 1 failed · run_command ×2, read_file" once reply text or the end of the turn closes it, "Used N tools" from history.
  - A call with no result when its turn ends is **stopped** (not failed). A call held for approval is **waiting for you**, then **allowed** or **denied**.
  - Images a tool returns appear below the group as a separate preview; click one for full size. That covers agent-computer screenshots from `get_desktop_state`, `get_browser_state` and `zoom`.
  - `internal/chat` reads both shapes: MCP `{content:[{type:image,data,mimeType}]}` and Claude Code's Anthropic blocks `[{type:image,source:{type:base64,media_type,data}}]`. It keeps up to 4 images per call, and drops Claude's `[Image: source: …]` placeholder text.
  - The agent panel's Library lists screenshots under Media with thumbnails (the newest 30).
- **Agent computer in the app:** an agent using `mcp-desktop` shows an "Agent computer · Open screen" card in its panel (plus ↗ for the browser), and the tray has "Agent computer…".
  - The card shows the sandbox state, **Awake** or **Asleep** (also Starting or Not started), with a button row below it: Wake / Sleep, Open screen, ↗ (`AgentComputerStatus`, `WakeAgentComputer`, `SleepAgentComputer` in `internal/desktop/computer.go`, using the saved URL and token). Reading the status never wakes it.
  - Both open the live screen as a **split pane** beside the chat (spec 103, `frontend/screen.js`): Go fetches a single-use ticket (`AgentComputerTicket`, POST `/ticket` with the saved token) and the webview opens desktop-gw's `/ws/screen` itself, so the token never reaches JavaScript. An iframe isn't possible: desktop-gw sends `frame-ancestors 'self'`.
  - The pane shares the right side with the agent panel. Drag the divider to resize; ⤢ **Fill** covers the window (Esc returns), and it works in macOS full screen. Watch-only until **Take control**; ⌘ shortcuts stay with PiBot and ⌘⎋ releases. × closes the stream.
  - **Terminal** (spec 118, `frontend/terminal.js`): a Screen | Terminal switch in the pane's bar, a Terminal button on the card, and `/terminal` open a shell on the agent computer (`bash -l` as the desktop user, real PTY, live resize) through desktop-gw's `/ws/shell`. Go fetches a shell-scoped ticket (`AgentComputerShellTicket`, `POST /ticket?scope=shell`), so the token stays in Go. The screen stream pauses while the terminal shows; the shell survives switching back and ends with × (SIGHUP). ⌘C copies, ⌘V pastes, ⌘K clears; Esc goes to the shell. A drop or exit shows `[disconnected]` or `[exited N]` and New shell; there is no silent reconnect. An older image answers "no shell yet".
  - Copy, Paste and Paste password (spec 104) were removed on 2026-11-15 at the user's request because they didn't work reliably. The pane has no clipboard; sign-ins come through spec 108 instead.
  - **Sign-ins** (spec 108, `internal/browsercookies`, `internal/desktop/signins.go`):
    - **Settings → Sign-ins:** pick a Chrome profile and tick sites (names and cookie counts only). **Sync now** copies their cookies into the agent computer's Chromium, and the first sync shows macOS's Keychain prompt for "Chrome Safe Storage". **Remove from agent computer** deletes them there, and unticking a site and saving does the same.
    - **↻ in two places:** on the card, in a "Signed in: …" row that folds open to list every site, like Instructions (read only while the computer is awake), and in the screen pane's bar.
    - **Auto-sync** (off by default) re-syncs when the card sees an awake sandbox that holds none of the ticked sites.
    - **Cookie values** stay in Go: they never cross the Wails bridge or reach the settings file.
    - **Needs a desktop-gw with `/cookies`** (`tmp/mcp-desktop-demo/desktop-gw/cookies.go`). An older image answers "doesn't support sign-ins yet".
  - ⧉ **Pop out** opens the old separate "Agent computer" window (`https://agent-computer…/#token=…` as a top-level page); ↗ opens it in the browser. Go builds both links itself: `desktop.AgentComputerLink` is a package function, not a Service method, so Wails doesn't bind it and no frontend call returns the token (↗ emits `browser-agent-computer`). Keep it that way.
  - Settings has an Agent computer section with the URL and token. The token is stored only in the 0600 settings file, and `Settings()` never returns it.
  - Switching or editing kagent profiles keeps these fields (they are global, not per profile).
- **Tool calls:** each `function_call` / `function_response` pair shows as one card (name, summary, running/done/error), with arguments and result on expand, as in kagent's chat. Mermaid blocks render as diagrams. A toolbar over each has − / level / + zoom (25 % to 400 %, starting at Fit; click the level to go back to Fit; the frame scrolls when zoomed) and a Source toggle.
- **Harness icons:** an agent's avatar is the mark of the product its Harness runs: Google ADK (the managed `kagent` runtime, matched by runtime only), Pi (pi, pi-go), Claude Code, Codex, Cursor, OpenCode, Hermes Agent or OpenClaw.
  - `kagent.HarnessIcon` decides from `ListHarnesses`: the runtime adapter first, then the BYO image name, then the harness name, matching whole words (so `pipeline` isn't Pi).
  - Other agents keep the coloured letter avatar.
- **Mascots for ADK agents** (spec 102, DESIGN.md D14): agents on the managed ADK runtime show a mascot instead of the ADK mark, one of 10 shapes in one of 8 colours with two eyes (`frontend/mascot.js`).
  - The choice is the `pi-bot/avatar: <shape>.<colour>` **label** on the Agent only (kagent's `UpdateAgent` keeps only spec and labels, so annotations can't be changed after create). Without it, `internal/mascot` derives a stable default from `namespace/name`, and Go sends the resolved value as `mascot`.
  - Right-click → **Change avatar…** or click the big avatar in the panel: shapes, colours, preview, Save / Reset to default / Cancel. Agents not labelled `part-of=pi-bot` show it disabled.
  - `roster.yaml` `avatar:` is the initial value, like `group:`; `pibot-sync` keeps a value picked in the app and carries it through other updates.
  - The SVGs and their sources (simple-icons CC0, kagent UI Apache-2.0) are in `cmd/pibot/frontend/icons/harness/README.md`. Single-colour marks invert in dark mode.
- **Agent panel** (the i button in the chat header, modelled on Grok's agent sidebar):
  - **Schedules** (spec 100, its own tab; the tab shows the count):
    - *Upcoming*: the agent's schedules in words (`internal/cronphrase`, e.g. "Weekdays at 11:00"), the next run, and an on/off switch that pauses or resumes. Click a schedule to expand it: raw cron and time zone, the prompt (6 lines, "Show all") and **Run now**.
    - *Recent runs*: the agent's scheduled-run executions with their state, each opening its session.
  - **Activity:**
    - *Computer*: the open chat's Substrate actor state (`GetSession`: Awake, Asleep or Starting), plus runtime, model (the ModelConfig's `spec.model`, e.g. `gpt-5.6-luna`, with the ModelConfig name beside it), tools, status, revision and instructions.
    - The chat's sandbox row also shows its sandbox ID (the actor `session-<id>`), its checkpoint count, and two buttons, disabled while a reply streams:
      - **Checkpoint** saves the chat at its latest turn (`CheckpointService.CreateCheckpoint`; it needs the newest task id as `expected_head_task_id`).
      - **Clone chat** checkpoints, then `ForkSession`s into a new chat named "<title> (clone)" with its own actor, and opens it.
      - Verified 2026-11-14: checkpoints are READY at once, and the fork got its own actor.
  - **Report this chat** (spec 105): a button next to Checkpoint and Clone chat. It opens a form below the Computer card with 👍 / 👎 and an optional comment, then sends a Langfuse score `user_feedback` (BOOLEAN) on the kagent session id, with agent, harness, model, the session's revision and the failed reply's error and `ref`. kagent has no feedback API, so ratings live in Langfuse next to the traces (Langfuse Cloud EU, exported by `observability/langfuse-otel`). The score id is `pibot-chat-feedback-<session id>`, so a new rating replaces the old one. Keys are set in Settings → Langfuse (0600 file; `Settings()` returns only `langfuseKeySet`).
  - **Library:** All / Links / Files / Media, grouped This week / Older, built from the agent's 15 most recent chats. It collects file parts, files the agent wrote with `Write`/`Edit` tools, `/data/...` paths it mentioned, and links. kagent has no workspace-file API, so a file opens the chat it appeared in.
  - There is no sleep/wake button: the k3s controller returns Unimplemented for `SuspendSession`/`ResumeSession`. Grok's Voice chat has no kagent counterpart and is left out.
- **Background chats** (spec 115):
  - **Reconnect:** a dropped reply stream reconnects by itself ("Reconnecting… (n)", backoff 1 s → 30 s, about 2 min), through `SubscribeToTask` once the task is known, or by re-sending the same message id (kagent de-duplicates it).
  - **Leaving a chat:** changing chat or agent no longer cancels a reply, and a profile switch only detaches. Only Stop cancels.
  - **Parallel replies:** several chats can reply at once. Spinners mark running chats and agents, and an accent toast says when a background reply finished (click opens it).
  - **Attaching:** opening a chat whose task still runs, also after a restart, attaches to it (`History` returns `running`, then `Attach`).
  - **Caches:** transcripts are cached in memory while `ListSessions` reports the same `updatedAt`, and the agent list for 30 s. Both are cleared on a server switch.
- **Markdown files** (spec 116): a `.md` file an agent wrote whole (`Write`, `write_file`, `create_or_update_file`) or sent as an inline file part shows as a chip (`▤ name.md · size`) with small Copy and Download icons. Clicking it opens a rendered preview sheet (GFM, Mermaid, Source toggle, Esc closes). Download goes through the native save dialog (`SaveTextFile`, `desktop.SetSaveDialog`). Edits and merely mentioned paths have no content in the chat, so no preview.
- **Local session logs** (spec 111): every turn the app runs (what you sent, answers to pauses, each raw stream event, errors, stops) is appended to `~/.pi-bot/agent/sessions/<kagent session id>/events.jsonl`, with `meta.json` (agent, created). Same layout as pi-go's `~/.pi-go/sessions`. `PIBOT_SESSIONS_DIR` moves it. Folder 0700, files 0600, never uploaded; tool image data is replaced by its size. Kept forever and always on (user's choice, 2026-11-15). Read with `jq`.
- **Profiles** (spec 113): several kagent servers, each a name, a URL and a proxy.
  - The proxy is None (direct, the default since 2026-11-16), System (environment), or Custom `http://`, `https://` or `socks5://host:port`, with optional `user:pass@`.
  - **SSH** (spec 114): an SSH host such as `k3s`. The app runs `/usr/bin/ssh -N -D 127.0.0.1:<port> -o BatchMode=yes … -- <host>` (`internal/sshproxy`) while the profile is in use, and stops it on a switch or quit. It restarts a dropped tunnel once per request. It uses `~/.ssh/config`, keys and the agent (1Password for k3s) and never takes a password. `-proxy ssh://k3s` works too.
  - The selector at the bottom left of the sidebar (`● <profile> · <user>`) switches with one click. The app starts over, as on any server change.
  - The watcher's `Reset` drops the old server's alerts and re-seeds, so a switch raises no flood of notifications.
  - The built-in **Default** (`kagent.DefaultURL`) can't be removed; only its proxy can change.
  - A pre-113 `kagentUrl` migrates into a profile, keeping a copy as `settings.json.pre-113`.
  - The proxy password is never returned to the UI or logged.
- **Theme** (spec 117): Settings → Appearance, System (default) · Light · Dark, saved as `theme` in settings.json and applied at once in every window (`frontend/theme.js` sets `<html data-theme>`; `style.css` keys dark rules on it, never on `prefers-color-scheme`). A forced theme paints an opaque background. The macOS title-bar area takes a new choice at the next launch (Wails sets window appearance only at creation).
- **Settings** (gear in the sidebar footer, "Manage profiles…" in the selector, or "Settings…" in the tray): profiles with Use / Edit / Remove, and an Add/Edit form with Test.
  - Precedence at launch: `-url`, then `PIBOT_KAGENT_URL` (both with `-proxy`, else `PIBOT_KAGENT_PROXY`, else none), then the active profile (`<UserConfigDir>/pi-bot/settings.json`), then Default. Picking a profile switches even when `-url` decided at launch.
  - `KAGENT_TOKEN` goes only to the launch endpoint's host and the default one, so testing or switching to another URL never sends it.
- Reused from `cncf/kagent/kagent-mobile`: API research, A2A mapping and history de-duplication rules (ported in `internal/chat`), author colouring, and the app icon. The Swift code itself is not reusable in Wails.

## 9. Specs first

Every feature, behaviour change or new component starts as a spec in `specs/`. Code waits for an approved spec, and the spec stays true after the code lands. This covers new agents and connectors, roster or schedule semantics, and app features.

### 9.1 Layout

```text
specs/
  README.md                 # index: id, title, status, last updated
  NNN-<slug>/
    brief.md                # problem, goals, non-goals, options considered (egm-brainstorm's concepts_brief.md)
    design.md               # the spec (egm-draft's design_draft.md, moved here)
    review.md               # optional: review findings and how each was resolved
    plan.md                 # ordered, independently verifiable steps (writing-plans / to-tickets)
```

- `NNN` is the next free three-digit number. `000`–`099` are reserved for as-built specs of the existing app (see 9.4).
- `design.md` starts with a header: `Status: Draft | In review | Approved | Implemented | Superseded by NNN`, `Updated: YYYY-MM-DD`, and links to the code packages it covers.
- Specs are in English, like the rest of `docs/`. They never contain backup or transcript content (§2). Refer to an agent by slug, not by what it said.
- Cross-cutting decisions also go into `docs/DESIGN.md` as a `D<n>` entry, and component changes into `docs/ARCHITECTURE.md`. The spec links to them rather than copying them.

### 9.2 Workflow and skills

Skills are declared in `apm.yml` and pinned in `apm.lock.yaml`. Run `make skills` (`apm install --frozen`) after cloning or after a bump. It deploys them to `.claude/skills/`, `.agents/skills/` and `.codex/agents/`, which are generated and ignored. To add or bump a skill, edit `apm.yml`, run `apm install` (or `apm update`), and commit both files together.

| Step | Output | Skills |
|---|---|---|
| 1. Explore | `brief.md` | `egm-brainstorm` (default), `brainstorming` (Superpowers), `grill-with-docs`, `domain-modeling`, `principle-model-the-domain` |
| 2. Draft | `design.md` (Draft) | `egm-draft`, `to-spec` (when the design came out of a conversation), `spec-driven-development` (objectives, boundaries, test strategy), `architect` (pstack, structural choices), `documentation-and-adrs`, `technical-writing` |
| 3. Review | `review.md`, `design.md` (Approved) | `egm-review` (fresh-eyes reviewers), `egm-resolve`, `egm-review-loop`, `interrogate`, `sharpen`, `blast-radius` (what else breaks) |
| 4. Plan | `plan.md` | `writing-plans`, `planning-and-task-breakdown`, `to-tickets`, `principle-sequence-verifiable-units` |
| 5. Build | code + tests | `executing-plans`, `subagent-driven-development`, `implement-spec`, `incremental-implementation`, `test-driven-development`, `systematic-debugging` |
| 6. Verify | evidence in the PR | `verification-before-completion`, `principle-prove-it-works`, `show-me-your-work`, `requesting-code-review`, `receiving-code-review` |
| 7. Maintain | `design.md` (Implemented) | `egm-drift-report specs/`, then fix the spec or the code |

Rules:

- **The user approves the design.** An agent moves `design.md` to `Approved` only after the user's explicit OK in the conversation. Steps 4–6 never start on a Draft.
- Small changes can merge steps: a one-file change may go straight from a short `brief.md` to `plan.md`, but it still gets a spec folder and still needs approval.
- **Keep specs current.** If the implementation diverges from the design, update `design.md` in the same change and say why. Before finishing a change, run `egm-drift-report` on the touched spec folders and resolve what it reports. Set `Implemented` when the code is merged, and update `specs/README.md`.
- A spec that is replaced is marked `Superseded by NNN`, not deleted.
- Skills that suggest Python or TypeScript scripts, or npm tooling, are overridden by §3: helpers are Go.
- EGM installed through APM has no `${CLAUDE_PLUGIN_ROOT}`. When an EGM skill asks for `docs/claude.md` or `resources/...`, read them from `apm_modules/google/elephant-goldfish-model/`.

### 9.3 Spec content

`design.md` covers, in this order: context and problem; goals and non-goals; user-visible behaviour (app, channel, schedules); design (components, data flow, kagent API calls, CRDs touched, failure modes); security and privacy (Secrets, egress, personal data); test plan (unit with `httptest` fakes, cluster smoke test, what proves it works); rollout and rollback on the live cluster (§7); open questions. Mark inferred content as inferred, as everywhere else (§2).

### 9.4 Specs for the existing app

The app, `pibot-sync`, `pibot-probe` and the roster were built before this rule. Backfill as-built specs in `000`–`099` with `egm-bootstrap` (or `egm-draft` per component), status `Implemented`, describing what the code does today, not what it should do. Planned changes then go into new specs that reference them. Order: `internal/roster` + `pibot-sync`, `internal/kagent` + `internal/grpcweb`, `internal/chat`, `internal/watch`, `cmd/pibot` (desktop app).
