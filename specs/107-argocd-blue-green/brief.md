# 107 brief: Argo CD for the whole cluster, blue/green kagent

Updated: 2026-11-15

## Problem

The k3s host runs one kind cluster (`kagent`) that was built by hand:
- 7 Helm releases.
- About 15 components applied with `kubectl`.
- Two ConfigMaps replaced outside Helm (AGENTS.md §4.2).
- 9 Secrets created out of band.

Nothing can rebuild it. An upgrade of kagent or Substrate means changing the only copy in place, which is why AGENTS.md forbids upgrades without asking. A failed upgrade has no way back except the backups in `/tmp`.

## Goals

- Everything the cluster needs is in git under `deploy/argocd/`, and Argo CD applies it.
- A second cluster ("green") can be built from git next to the live one ("blue"), checked, and switched to with a small, reversible cutover.
- The two hand-made ConfigMap changes become Helm values, so a future upgrade can't silently drop them.

## Non-goals

- Upgrading kagent, Substrate or the kind node. The first green cluster runs the same versions as blue, to prove the mechanism. A real upgrade is a separate decision.
- Secrets in git, including encrypted ones. That would need a new dependency (SOPS, Sealed Secrets or External Secrets) and a decision under AGENTS.md §3.
- Managing roster Agents and schedules with Argo CD. `pibot-sync` keeps them, because schedules aren't CRDs and app-set labels must survive.
- agentgateway on the host's Docker. It isn't in the cluster.

## Options considered

- **Blue/green scope** (the user chose two kind clusters, 2026-11-15):
  - **Two kind clusters** on the same host: chosen. kagent's CRDs and webhooks, and Substrate, are cluster-wide, so two versions can't share one cluster.
  - **Agent-level slots** in one kagent: rejected. It doesn't cover platform upgrades.
  - **Both**: deferred. Agent slots can come later as their own spec.
- **Where Argo CD runs:**
  - **One Argo CD per cluster, each managing only itself**: chosen. Tearing down blue never takes away green's deployer, and no cluster holds another's credentials.
  - **One Argo CD managing both**: rejected. It has to live in one of the slots, or in a third cluster that costs more memory.
- **Git source** (the user chose pi-bot origin, 2026-11-15): pi-bot `origin` on the tailnet Forgejo/Gitea, with a read-only deploy key. A separate GitOps repo was the alternative.
