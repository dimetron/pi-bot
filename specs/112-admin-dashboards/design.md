# 112 Admin dashboards

Status: Approved
Updated: 2026-11-16
Code: `cmd/pibot/frontend` (new `dashboards.js`), `internal/desktop`, `internal/kagent`, later `cmd/pibot-observer` + `internal/observer` (phase 2), `deploy/observer.yaml` (phase 2)
Builds on: [006 desktop app](../006-desktop-app/design.md), [100 schedules](../100-schedules-in-agent-panel/brief.md), [101 agent computer](../101-agent-computer-in-substrate/design.md). Brief: [brief.md](brief.md).

## 1. Context and problem

See [brief.md](brief.md): the platform under the agents is invisible in the app, the Alerts tab is a flat list of scheduled runs, and the user wants dashboards in the style of the Agent Substrate landing page (actor grid, egress flow, tool hub, team tree).

## 2. Goals and non-goals

**Goals:**

- A **Dashboards** tab in place of Alerts, with four pages: **Substrate**, **Tools**, **Cluster**, **Egress**.
- Alerts move to where they belong: a badge on each agent in the sidebar, and the list inside the agent panel.
- Phase 1 uses only the kagent API and data the app already has. Phase 2 adds `pibot-observer` for Kubernetes and Prometheus.
- The look of the reference visuals, drawn with hand-written SVG and CSS. No chart library (§3 dependency budget).

**Non-goals:**

- Pod-to-pod traffic edges. The cluster has no mesh or Hubble; installing one is its own decision.
- Editing anything from a dashboard (scaling, deleting pods, changing policies). Read-only, except opening a chat.
- Grafana replacement: no arbitrary queries, no time-range picker beyond 1 h / 24 h.

## 3. User-visible behaviour

### 3.1 Alerts

- **Agent badge:** an agent with unread alerts shows a small badge at the right of its row: red ● if any unread run failed, else the accent colour with the unread count. Hover lists the schedules. Click opens the agent panel's Schedules tab.
- **List:** the agent panel's Schedules tab gets an **Alerts** section above Recent runs: that agent's alerts, unread first, with Mark read. The tray, notifications and the tray's unread count stay as they are; the tray's "Alerts" opens the newest unread alert's agent at its Schedules tab (event `open-alerts`). A red ● means an unread run FAILED or TIMED_OUT.
- The top-level Alerts tab is removed.

### 3.2 Dashboards tab

The sidebar tabs are **Chats / Dashboards** and switch only the main area: search, group buttons and the agent list stay in the sidebar for both (user, 2026-11-16). On Dashboards, clicking an agent selects it without leaving the page (re-clicking the selected agent does nothing, so a streaming turn isn't stopped); the Tools page follows that selection, so it has no agent picker. A tab bar of pages; the chosen page is remembered (localStorage). Each page refreshes every 10 s while visible and stops when hidden. Each card shows "updated 3 s ago" and, when a source fails, a muted warning in the card instead of an error page.

**Substrate** (phase 1, from `SystemService`): three full-height columns, Workers | Templates | Actors; the actor card takes the rest of the width and its squares scale (10-30 px) to fill it; narrow windows stack them (user, 2026-11-16). Workers lay out in two columns that grow with the list instead of scrolling; idle worker cards show only the pod and "idle".

- **Actors** card. Header: `ACTORS` and "N actors · R running · (U resuming ·) S asleep (· C crashed)" from the summary's status counts. Below, one square per actor, wrapping, newest first, capped at 1,000 (then "+N more"; the cap is the one `internal/kagent` fetches).
  - Running: filled accent. Resuming / creating: accent outline. Suspending: dashed outline. Suspended: dim fill. Failed: red outline.
  - Hover: agent name, chat title, state, worker, crash, age. **Click selects** the actor (user, 2026-11-16): it gets a ring, the worker pod hosting it and its agent's Templates row are highlighted, and the router line shows that actor → worker (or "no worker (asleep)"), its agent, chat and crash, with **Open chat**. Clicking a worker card highlights the actors it holds. Click again or Esc clears. With an agent selected in the sidebar (user, 2026-11-16), its actors keep an accent ring and the rest dim, the workers running them and its Templates row are marked, and the router line summarises it ("assistant · 6 actors · 1 on …-vmvpr · N crashed"); an actor clicked on the page takes priority. Picking another agent in the sidebar redraws the page. Double-click an actor opens its chat. Sandboxes created through kagent-api (`agent-computer`, `skills`) show with a small corner mark.
  - A legend row under the grid.
- **Router line:** "⇄ atenet router  actor/<name> → <worker>" for the actor that most recently changed state, from the worker assignments. (Inferred: the API gives assignments, not live routing events, so this is the latest assignment, not every request.)
- **Warm worker pods:** one card per worker, busy ones first: pod name (worker names are UUIDs), the actor it holds (or "idle"), "running in sandbox", and two bars, CPU and memory allocated vs capacity. Every worker reports the whole node as its capacity (live, 2026-11-16: 8 CPU, 15.4 GiB, 1,000 actors), so the bars read "of node". Header: "N pods · M busy".
- **Templates:** actors per agent (template name without its revision suffix), most first, with a stacked strip of their states. A name with no agent now (deleted or test agents such as `pr-review-fixture`) is struck through.

**Tools** (phase 1, from agents and the live stream):

- The agent selected in the sidebar; with none selected, the page asks for one. Its card draws the agent's avatar in the middle and its tools around it on a ring: each MCP server as an icon tile (simple-icons where one exists: GitHub, Linear, Hugging Face, Slack, Notion, Figma, Atlassian, Grafana, Stripe, …; else the letter avatar), each sub-agent as a circle.
- While a turn of that agent streams, a dot travels along the link of the tool being called (from the `tool` events), and the tile pulses until its result arrives; an error turns the dot red.
- **Team** view for an agent with sub-agents: the orchestrator pill on top, sub-agents below on curved links, the one whose `author` is speaking lit, and a live line "Looping in <sub-agent>…".
- Header: "N MCP servers · M sub-agents". (Changed from "RemoteMCPServers · N tools": the kagent API gives an agent's server names, not each server's tool count.) A line under the ring shows the call in flight, "idle", or a hint to open a chat.
- **Live scope:** stream events reach the app only for the open chat, so only that agent animates. A call is placed on a ring node by the server the harness names (`mcp__<server>__<tool>`), a sub-agent called as a tool, or a server whose first name segment the tool name contains; otherwise only the line under the ring shows it (inferred mapping; ADK tool names usually carry no server).

**Cluster** (phase 2, from `pibot-observer`):

- Node strip: CPU and memory used vs allocatable, as two bars with the percentage.
- One row per namespace: name, pod count, and a square per pod (same square style: green ready, amber pending, red crash-looping or failed, dim completed). Hover: pod, status, restarts, CPU, memory. Namespaces sorted by CPU.
- Top pods: the 10 heaviest by CPU and by memory, each with a 1 h sparkline.

**Egress** (phase 2):

- The flow drawing: agents (or sandboxes) on the left in a dashed "gVisor sandboxes" box, the egress gateway as a vertical bar, hosts on the right. Allowed hosts that saw traffic in the last hour: green dot, request count. Refused hosts: red dot, struck through, count. Links curve from sandbox to gateway to host; a dot runs along links with traffic in the last minute.
- Filter by agent: shows that agent's allowed origins (from its EgressPolicies), dimming the ones never used.
- **Into actors:** atenet-router requests per route and status for the last hour (e.g. `substrate-actors-tunneled` 200 / 503), as a stacked bar.

### 3.3 Style

- Cards on the panel background with 12 px radius; section labels in uppercase monospace, muted; counts in monospace.
- One accent (the app's), green `--ok` for allowed, red `--bad` for refused or failed.
- Animated dots and pulses use CSS; all static under `prefers-reduced-motion`.
- Works in light and dark mode: the reference is dark; light mode uses the same layout with the light tokens.

## 4. Design

### 4.1 Phase 1

**`internal/kagent`:** `SubstrateSummary`, `SubstrateActors` (all pages, up to 1,000), `SubstrateWorkers`. Each returns a small Go struct, not the protos, and drops `actor_templates` runtime configuration (the proto warns it may hold credentials).

- **Decode failure is version skew, not bad data (checked 2026-11-16):** `GetSubstrateSummary` and `ListSubstrateWorkers` fail with "string field contains invalid UTF-8" because our pin decodes with the wrong schema. `go.mod` pins kagent `v1.0.0-alpha17` (Substrate protos `v0.6.0-alpha3`), while the controller is `alpha17-76`, and upstream's 76th commit after alpha17 (`4a5c758`, #3520) moved to Substrate `v1.0.0-rc2`. The failing fields (`workers.labels.value`, `actor_templates.resources.limits.quantity`) hold encoded messages (seconds + nanos) under the new schema. Decoding the same captured responses with `github.com/kagent-dev/kagent/go v0.0.0-20261104170446-4a5c758598a9` + `replace go.ate.dev/substrate => github.com/kagent-dev/substrate v1.0.0-rc2` succeeds for all three RPCs. **Fix:** bump both pins to those versions (a recorded dependency decision in AGENTS.md §3; the "bump only together with the cluster" rule is satisfied because the cluster already runs the newer build). The controller's exact commit `285b0158` is not on upstream, so `4a5c758` is the closest public match (inferred). No `internal/grpcweb` workaround.

**`internal/desktop`:** `Substrate() (SubstrateView, error)`: summary + actors + workers joined with the app's agents and chat titles (actor `session-<id>` gives the chat; its template `<agent>-<12 hex>`, stripped of the suffix and matched exactly in the same namespace, gives the agent. That naming is observed on the live controller, not an API contract: inferred). The chat title is filled only when the app already derived it; no extra calls. Each source fails on its own into `errors`. One call per refresh; results cached 5 s so two windows don't double the load.

**Frontend:** `dashboards.js` (ES module) with one render function per page and inline SVG for links and HTML for tiles and dots (placed by percent, so neither distorts). Pages are rebuilt off-screen and morphed in place with app.js's `morph`, so hover survives a refresh; clicks are delegated through `data-*` attributes because a reused node keeps its original listener.

**Alerts:** `internal/watch` already gives `Alert.Agent`; the sidebar groups unread by agent. No Go change.

### 4.2 Phase 2: `pibot-observer`

- `cmd/pibot-observer`, `internal/observer`: pure Go, `CGO_ENABLED=0`, stdlib HTTP.
- **Endpoints** (JSON, Bearer token, GET only): `/cluster` (nodes, namespaces, pods with status, restarts, CPU, memory), `/pods/top?by=cpu|memory&range=1h`, `/egress?agent=` (allowed origins from EgressPolicies, traffic and refusals from Prometheus), `/router` (atenet-router requests by route and status).
- **Kubernetes:** in-cluster ServiceAccount `pibot-observer` with a ClusterRole of get/list/watch on pods, namespaces, nodes, and the kagent `egresspolicies`, `agents`, `agenttemplates`. No Secrets, no exec, no writes. Talks to the API server with the projected token and the stdlib client (no client-go, §3).
- **Prometheus:** fixed PromQL templates only, to `http://prometheus.kagent:9090`; the agent name is the only parameter, validated as DNS-1123.
- **Scrape for atenet-egress:** add the egress gateway pod as a Prometheus target (scrape annotation or a job in ConfigMap `kagent/prometheus`). Which metrics carry the destination host and the refusal is to be confirmed on the live gateway (plan step). If it has no per-host metric, refusals come from its access log instead (open question).
- **Reach:** a Tailscale Ingress `pibot-observer` (tailnet only), like `agent-computer`. The token is a Secret `pibot-observer-auth`; the app keeps it in the settings file (0600) next to the agent computer's, and `Settings()` never returns it.
- **Deploy:** `deploy/observer.yaml` (Deployment, Service, SA, ClusterRole + binding, Ingress), image `localhost:5001/pi-bot/pibot-observer` by digest, labelled `part-of: pi-bot`.

### 4.3 Failure modes

- kagent or the observer unreachable: each card shows its own warning; the rest still render.
- More actors than the cap: the grid shows the newest and "+N more".
- An actor without a matching session (sandboxes, deleted chats): shown, not clickable.

## 5. Security and privacy

- Phase 1 reads only what the app's kagent identity already reads. Template runtime configuration is dropped in Go and never reaches the webview.
- Phase 2 adds a cluster-wide read of pods and kagent CRDs. The ServiceAccount can't read Secrets, ConfigMaps or logs, can't exec, and can't write. Pod names and namespaces travel over the tailnet only. The Bearer token never reaches JavaScript.
- Egress host names may reveal what agents browse (e.g. a bank). They stay inside the app; nothing is sent to third parties.

## 6. Test plan

- `internal/kagent`: Substrate calls against a fake gRPC-Web server; existing tests still pass after the kagent/Substrate pin bump.
- `internal/desktop`: `Substrate()` joins actors to agents and chats; unknown actors stay unlinked; cache.
- `internal/observer`: handlers with `httptest` fakes for the API server and Prometheus; PromQL parameter validation; RBAC manifest reviewed with `kubectl auth can-i --as=system:serviceaccount:kagent:pibot-observer` (no secrets, no exec, no writes).
- Manual: the four pages in the rebuilt app, light and dark, reduced motion.
- Done 2026-11-16: the frontend served with a stub Wails runtime and fixtures made by the real `desktop.Service` from captured live responses (34 agents, 181 actors, 15 workers), checked in Chrome in light and dark: badges, actor grid, router line, worker cards, templates, tool hub, team card. The live dot was checked by adding its classes by hand.
- Cluster smoke test (phase 2): `/cluster` and `/egress` answer through the Tailscale URL with the token, 401 without.

## 7. Rollout and rollback

- Phase 1 is app-only; rollback is the previous build.
- Phase 2 changes the cluster: a new Deployment, ServiceAccount, ClusterRole, Ingress and Secret, and a Prometheus scrape change. Each is shown as a `kubectl diff` and needs the user's OK (§7). Rollback: `kubectl delete -f deploy/observer.yaml` and restore ConfigMap `kagent/prometheus` from its backup.

## 8. Open questions

1. **Prometheus access:** pibot-observer (recommended), or a plain Tailscale Ingress for Prometheus (faster, no auth), or the kagent-tool-server MCP (cluster-admin)?
2. **Refused hosts:** if the egress gateway has no per-host metric, may the observer read its access log (needs `pods/log` in `ate-system`, a broader permission)?
3. ~~Actor states~~ **Resolved 2026-11-16:** every actor carries `status.state` (plus worker assignment, crash and snapshots); the earlier "no status" came from the old schema. The first page of 50 had 35 `SUSPENDED` and 15 `CRASHED`, so the grid needs the Crashed style (red outline) from day one, and its hover should show `status.crash`.
4. Keep a top-level Alerts view as well, or is the per-agent badge and list enough?
