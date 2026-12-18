# 112 brief: admin dashboards

## Problem

The app shows agents and chats, but not the platform under them. To see why a turn failed (a 503 from atenet-router, a sandbox that won't wake, a host the egress gateway refused, a pod near its memory limit), the user runs `kubectl` and PromQL over SSH. The Alerts tab only lists finished scheduled runs, and the agent list doesn't show which agents have them.

TODO.md "Admin Dashboards": replace Alerts with a Dashboards tab, an alert icon per agent, a cluster monitor (namespaces, pods, CPU/memory from Prometheus), a Substrate dashboard, traffic between pods and to the outside.

## Visual direction (user, 2026-11-15)

The user pointed at the Agent Substrate / kagent landing-page visuals as the look to use:

- **Actor grid:** one small square per actor, dim when suspended, filled accent when running, outlined when resuming. A header line with counts ("144 agents · 4 running · 140 asleep"), a router line ("⇄ atenet router actor/browser-106 → worker-2"), and warm worker pod cards with the actor each runs and a usage bar. A legend: running, resuming, suspending, suspended.
- **Egress flow:** sandboxes on the left, the egress gateway as a vertical bar, hosts on the right; green dots for allowed hosts, red dots and struck-through names for refused ones, curved links between them.
- **Tool hub:** the agent in the middle, its MCP servers around it as icon tiles, dots travelling along the links.
- **Team tree:** an orchestrator pill with its sub-agents below as circles, the active one lit, and a live line ("Looping in Incident Commander…").

Dark cards, monospace labels, one accent colour, small animated dots, all still under `prefers-reduced-motion`.

## What the cluster offers (checked 2026-11-15)

| Need | Source | Reachable from the app today? |
|---|---|---|
| Actors, workers, pools, status counts | kagent `SystemService`: `GetSubstrateSummary`, `ListSubstrateActors`, `ListSubstrateWorkers` | Yes, over the existing gRPC-Web endpoint. `ListSubstrateActors` works (100+ actors, paged). `GetSubstrateSummary` and `ListSubstrateWorkers` failed to decode with the pinned alpha17 types; 2026-11-16: version skew, fixed by bumping the pin (design §4.1). |
| Agent tools and sub-agents | `ListAgents` / templates (already loaded) | Yes |
| Live tool calls and authors | the A2A stream (already parsed) | Yes |
| Alerts per agent | `internal/watch` (already in the app) | Yes |
| Namespaces, pods, status | Kubernetes API | No |
| Pod CPU and memory over time | Prometheus `kagent/prometheus:9090` (cadvisor `container_*`, 15 days) | No (ClusterIP) |
| Actor CPU and memory | Prometheus `ate_actor_stats_*` from atelet, by template | No |
| Traffic into actors | Prometheus `agentgateway_requests_total` from atenet-router, by route and status | No |
| Traffic out of sandboxes, refused hosts | atenet-egress | No: not scraped by Prometheus |
| Allowed hosts per agent | `EgressPolicy` CRs + `Agent.spec.egressPolicyRefs` | No (not in the kagent API) |
| Pod-to-pod edges | needs a mesh (ambient/ztunnel) or Hubble | Not available: no sidecars, no Cilium |

## Options considered for the data the app can't reach

1. **Tailscale Ingress for Prometheus.** Quick, but Prometheus has no auth (anyone on the tailnet reads all metrics), and it still doesn't give pods or EgressPolicies.
2. **`kagent-tool-server` MCP** (`prometheus_query_tool`, `k8s_*`). No new exposure, but that server also runs shell as cluster-admin; using it from a dashboard is far more power than reading needs.
3. **A small read-only Go service in the cluster** (`pibot-observer`): its own ServiceAccount with get/list/watch on pods, namespaces, EgressPolicies, Agents; a fixed set of PromQL queries; a Bearer token like the agent computer's; reached over a Tailscale Ingress. Most work, but least privilege, and it answers every row above.

Recommendation: **3**, in a second phase. The first phase uses only what the app already reaches.
