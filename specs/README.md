# Specs

Feature specs for pi-bot. Process, layout and skills: [AGENTS.md §9](../AGENTS.md#9-specs-first).

`000`–`099` are as-built specs of the existing app (§9.4). Each was written from the code and then checked against it by a separate reviewer; the findings and how each was resolved are in its `review.md`. Every spec ends with open questions where the code and the docs disagree.

| ID | Title | Status | Updated |
|---|---|---|---|
| [001](001-roster-sync/design.md) | Roster sync: `internal/roster`, `pibot-sync`, `deploy/roster.yaml` ([review](001-roster-sync/review.md)) | Implemented | 2026-11-15 |
| [002](002-kagent-client/design.md) | kagent client: `internal/kagent`, `internal/grpcweb`, `pibot-probe` ([review](002-kagent-client/review.md)) | Implemented | 2026-11-15 |
| [003](003-chat-mapping/design.md) | Chat mapping: `internal/chat` ([review](003-chat-mapping/review.md)) | Implemented | 2026-11-14 |
| [004](004-run-watcher/design.md) | Run watcher: `internal/watch` ([review](004-run-watcher/review.md)) | Implemented | 2026-11-15 |
| [005](005-desktop-service/design.md) | Desktop service: `internal/desktop`, `internal/settings`, `internal/cronphrase` ([review](005-desktop-service/review.md)) | Implemented | 2026-11-15 |
| [006](006-desktop-app/design.md) | Desktop app: `cmd/pibot`, frontend, packaging ([review](006-desktop-app/review.md)) | Implemented | 2026-11-15 |
| [007](007-agent-computer/design.md) | Agent computer: shared mcp-desktop, Tailscale Ingress, viewer window, settings ([review](007-agent-computer/review.md)) | Implemented | 2026-11-15 |
| [008](008-cluster-manifests/design.md) | Cluster manifests: `deploy/` egress, skills sandbox, ModelConfigs, Claude proxy, Ingress ([review](008-cluster-manifests/review.md)) | Implemented | 2026-11-14 |
| [009](009-grok-bot-backup/design.md) | Grok Bot backup exporter: `scripts/grok-bot-backup` | Implemented | 2026-11-15 |
| [100](100-schedules-in-agent-panel/brief.md) | Schedules move into the agent panel | Implemented (manual check in the rebuilt app pending) | 2026-11-15 |
| [101](101-agent-computer-in-substrate/design.md) | Agent computer in Substrate: idle sleep, Awake/Asleep in PiBot | Implemented | 2026-11-14 |
| [102](102-adk-agent-avatars/design.md) | ADK agent avatars: a shape and a colour per agent | Implemented (manual check in the rebuilt app pending) | 2026-11-15 |
| [103](103-agent-computer-split-view/design.md) | Agent computer screen as a split view in the chat window | Implemented (manual check in the rebuilt app pending) | 2026-11-15 |
| [104](104-agent-computer-clipboard/design.md) | Copy, paste and paste password between the Mac and the agent computer (+ 1Password research) | Withdrawn (buttons removed; didn't work reliably) | 2026-11-15 |
| [105](105-session-feedback/design.md) | Report a chat with 👍 / 👎 as a Langfuse session score | Implemented in the app (cluster trace link awaits OK; manual check pending) | 2026-11-15 |
| [106](106-knowledge-mcp/design.md) | knowledge-mcp: durable files, memory and search for every agent ([brief](106-knowledge-mcp/brief.md)) | Approved (alpha1, deployed) | 2026-11-15 |
| [107](107-argocd-blue-green/design.md) | Argo CD for the whole cluster, blue/green kagent on two kind clusters ([brief](107-argocd-blue-green/brief.md)) | Approved | 2026-11-15 |
| [108](108-agent-computer-sign-ins/design.md) | Agent computer sign-ins: sync cookies from the Mac's Chrome into the agent computer | Approved (coded; images not deployed) | 2026-11-15 |
| [109](109-chat-approvals/design.md) | Chat approvals and questions over kagent's HITL extension ([brief](109-chat-approvals/brief.md)) | Implemented (cluster ask_user round trip verified; manual check in the rebuilt app pending) | 2026-11-15 |
| [110](110-chat-turn-polish/design.md) | Chat turn polish borrowed from CopilotKit and OpenBot: work summary, stopped calls, live thinking, follow-scroll, queue, slash commands, intro | Implemented (manual check in the rebuilt app pending) | 2026-11-15 |
| [111](111-local-session-logs/design.md) | Local session logs: every chat turn appended to `~/.pi-bot/agent/sessions/<id>/events.jsonl` | Implemented | 2026-11-15 |
| [112](112-admin-dashboards/design.md) | Admin dashboards: Substrate actor grid, tool hub, cluster and egress pages, alerts per agent ([brief](112-admin-dashboards/brief.md)) | Approved (phase 1 coded; manual check in the rebuilt app pending; phase 2 not started) | 2026-11-16 |
| [113](113-kagent-profiles/design.md) | kagent profiles: several servers, selector in the sidebar footer, optional proxy per profile ([brief](113-kagent-profiles/brief.md)) | Implemented (manual check in the rebuilt app pending) | 2026-11-16 |
| [114](114-ssh-proxy/design.md) | SSH proxy mode for kagent profiles: the app runs `ssh -D` and tunnels kagent through it ([brief](114-ssh-proxy/brief.md)) | Implemented (live ssh check pending) | 2026-11-16 |
| [115](115-background-chats/design.md) | Background chats: automatic reconnect, parallel turns, transcript and agent caches | Implemented (manual check in the app pending) | 2026-11-16 |
| [116](116-markdown-preview/design.md) | Markdown file preview in chat: file chips with Copy and Download, a rendered preview sheet | Implemented (manual check in the app pending) | 2026-11-16 |
| [117](117-theme/design.md) | Light / Dark theme setting: System, Light or Dark in Settings → Appearance | Implemented (manual check in the app pending) | 2026-11-16 |
| [118](118-agent-computer-shell/design.md) | Agent computer shell through desktop-gw `/ws/shell` (phase 1); terminal sandbox in Substrate (phase 2, outline) ([brief](118-agent-computer-shell/brief.md)) | Approved (phase 1 in progress) | 2026-11-17 |
