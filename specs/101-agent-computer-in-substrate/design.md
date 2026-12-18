# 101 Agent computer in Substrate: sleeps when idle, Awake/Asleep in PiBot

Status: Implemented
Updated: 2026-11-14
Covers:
- [deploy/agent-computer.yaml](../../deploy/agent-computer.yaml)
- `tmp/mcp-desktop-demo/agent-computer-proxy/` (git-ignored demo repo: `main.go`, `kagent.go`, `tunnel.go`, tests, Dockerfile)
- [internal/desktop/computer.go](../../internal/desktop/computer.go)
- [cmd/pibot/frontend/app.js](../../cmd/pibot/frontend/app.js) (`agentComputerCard`, `renderAgentComputer`, `toggleAgentComputer`)

Extends [spec 007](../007-agent-computer/design.md). The user asked for this change ("Add Agent computer status - Awake or Sleep - run it in substrate") and chose the router authorization option below. The design was written alongside the code, not before it, so this records the result.

## Context and problem

The agent computer (desktop-gw + Xvfb + Chromium + cua-driver) ran as an always-on Deployment. It used 1 to 2 GB of RAM around the clock on an 8-core, 15 GB board, even when no agent was using it, and PiBot could not show whether it was in use.

## Goals and non-goals

- Goals: run it as a Substrate actor that suspends when idle and wakes on the next use. Keep the agents' MCP URL, egress policy and the tailnet viewer URL unchanged. Show Awake / Asleep in PiBot, with Wake and Sleep actions.
- Non-goals: a desktop per chat (that is `create_sandbox` by the agent itself); keeping Chromium's in-memory state across sleeps.

## Behaviour

- Agents call `mcp-desktop` as before. If the computer is asleep, the first call waits about 4 s while it wakes.
- The viewer (`https://agent-computer.<tailnet>/`) wakes it the same way. An open screen stream keeps it awake.
- After 15 minutes with no request and no open stream, it goes to sleep.
- PiBot's agent panel card reads "Awake · shared desktop", "Asleep · wakes when an agent or viewer uses it", "Starting…" or "Not started", with a Wake or Sleep button. Reading the status never wakes it.

## Design

```mermaid
flowchart LR
  agents["Agents (mcp-desktop)"] --> svc["Service mcp-desktop :8080"]
  viewer["Tailnet viewer / PiBot"] --> ing["Ingress agent-computer"] --> svc
  svc --> proxy["agent-computer-proxy<br/>(Deployment, 1 replica)"]
  proxy -- "kagent-api MCP:<br/>list/create/get/suspend/resume_sandbox,<br/>start_sandbox_process" --> ctrl["kagent-controller :8083/mcp"]
  proxy -- "mTLS CONNECT actor-upstream:8080<br/>ate-target-actor: kagent/session-&lt;id&gt;" --> router["atenet-router :8444"]
  router --> sb["Sandbox agent-computer<br/>(SandboxTemplate mcp-desktop)<br/>desktop-gw :8080"]
```

- **Why a proxy:** kagent does not forward sandbox ports (demo ADR gap 1), and kagent replaces the image entrypoint with its guest, so something must start the desktop and route to port 8080. Substrate's arbitrary-port ingress (HTTP CONNECT on the router, actor chosen by `ate-target-actor`) does the routing and resumes a suspended actor. The router admits callers by SPIFFE id.
- **Lifecycle (proxy):**
  - It finds the newest usable sandbox named `agent-computer`, or creates one (TTL 24 h).
  - It recreates the sandbox when fewer than 10 minutes of TTL remain.
  - On each request it checks desktop-gw `/healthz` (cached for 20 s). If the sandbox is suspended, it resumes it first. If the desktop doesn't answer, it runs `start-desktop.sh` with `GW_TOKEN` and `GW_LISTEN=0.0.0.0:8080` in the process environment (template env takes literals only).
  - The idle loop suspends the sandbox.
- **Actor name:** a kagent sandbox `<id>` is the Substrate actor `kagent/session-<id>` (verified with `ListSubstrateActors`).
- **Cutover:** the Service `mcp-desktop` selects the proxy pods, and the old Deployment is scaled to 0. The RemoteMCPServer, `mcp-desktop-egress` and Ingress are untouched.
- **Failure modes:**
  - Router denies the proxy (allow-list lost on a Helm upgrade): requests get 503 "desktop did not become healthy", and the router logs "network authorization denied".
  - Worker pool full: the router parks the request up to 5 s, then 503.
  - Sandbox expired: the proxy recreates it, and the Chromium profile in `/data` starts fresh.

## Security and privacy

- **Router allow-list:** one SPIFFE id added: `spiffe://cluster.local/ns/kagent/sa/agent-computer-proxy`. The ServiceAccount mounts no Kubernetes token and has no RBAC. The proxy reaches only actors through the router and the controller's MCP endpoint, which is in insecure auth mode on this cluster, as for every in-cluster caller.
- **Token:** desktop-gw still checks the token from Secret `mcp-desktop-auth` on every route except `/healthz`. The proxy's `/computer/*` endpoints require the same Bearer token. The token reaches the sandbox only through the process environment, never through git or logs.
- **Hardening:** the proxy runs as non-root on a read-only root filesystem, with all capabilities dropped.

## Test plan and evidence (2026-11-14)

- Unit tests:
  - the proxy: status mapping never creates or wakes; control endpoints need the token;
  - `internal/desktop`: status, wake and sleep against an `httptest` TLS server, plus the token check.
- Cluster checks:
  - before the allow-list change the router logged "network authorization denied" (the gate works);
  - after it, viewer 200, healthz 204, `/mcp` 401 without the token and 200 with it;
  - sleep: SUSPENDED immediately; wake on an MCP request: 4 s;
  - over the tailnet URL: healthz 204, viewer 200, status awake;
  - pi-go listed the desktop windows ("about:blank - Chromium") through the sandbox.

## Rollout and rollback

Applied with the user's approval of the router option. To roll back:
1. restore the Service selector (backup `/tmp/mcp-desktop-svc.backup.yaml` on k3s);
2. scale Deployment `mcp-desktop` to 1;
3. delete `deploy/agent-computer.yaml`'s objects and the sandbox `agent-computer`;
4. optionally restore `/tmp/atenet-router-cm.backup.yaml`.

## Addendum 2026-11-14: web access, site lists, cursor

- **What changed:** the desktop's Chromium had no egress once it moved into the sandbox.
- **Approaches that don't work:**
  - Substrate rejects `CONNECT` from sandboxes ("CONNECT egress is not supported"), so a forward proxy of our own can't keep TLS end to end.
  - kagent emits only intercepting `https` rules, so Substrate's `tls_passthrough` isn't available.
- **Adopted (the user chose "both layers"):**
  - **Trust:** the gateway CA is imported into Chromium's NSS database at start.
  - **Allow lists:** ConfigMap `agent-computer-sites` `allow-*.txt` become EgressPolicy `agent-computer-web-egress` (server-side apply by the proxy).
  - **Deny lists:** `deny-*.txt` (hosts-file format accepted) become Chromium's `URLBlocklist`, written via `write_sandbox_file` to `/data/workspace` and linked from `/etc/chromium/policies/managed`.
- **Cursor:** the overlay is a small "+" (cua-driver theme `dev.pibot.cursor.plus`), which desktop-gw sets on each MCP session.
- **Verified:**
  - Google loaded in the desktop;
  - the policy synced 48 origins;
  - the deny list was written;
  - a new MCP session drew the "+" at the action point.
- **See also:** ARCHITECTURE §3b.

## Open questions

- Background polling: none seen. On 2026-11-14 the idle suspend fired on its own (18:20:58 UTC), and the proxy request log (image v2) showed the only later wakes came from PiBot (viewer, /ticket, screen stream), none from kagent or the Ingress.
- The Helm drift: substrate's `atenetRouter.ingressAllowedSPIFFEIDs` must carry the new id on the next upgrade.
