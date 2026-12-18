# 107: Argo CD for the whole cluster, blue/green kagent

Status: Approved (user, 2026-11-15)
Updated: 2026-11-15
Brief: [brief.md](brief.md)
Covers:
- new `deploy/argocd/`: bootstrap, per-slot roots, components, kind configs
- new `scripts/chart-export`: Helm release → OCI chart
- new `scripts/cluster-export`: live objects → clean manifests, for review
- new `cmd/pibot-bg`: Secret copy, database move, schedule cutover (Go, AGENTS.md §3)
- existing `deploy/*.yaml` ([008](../008-cluster-manifests/design.md)), `pibot-sync` ([001](../001-roster-sync/design.md))

## 1. Context

Inventory of the live cluster `kagent` (kind, `kindest/node:v1.35.0`, arm64), read on 2026-11-15:

| Component | Namespace | Installed by | Version | Notes |
|---|---|---|---|---|
| kagent-crds, kagent | kagent | Helm | `v1.0.0-alpha17-76-g285b0158` (dev) | The chart isn't published anywhere. The k3s checkout `~/src/kagent` is at `bd7a91ae`, not the release commit. `controller.sandboxes.guestImage` was set by a ConfigMap replace. |
| kagent-postgresql | kagent | kagent CLI | `postgres:18-alpine` by digest | PVC 500Mi: sessions, tasks, schedules, checkpoints. Substrate's DB users are probably here too (inferred from the `substrate-postgres-*` Secrets). |
| kagent-tools, kagent-ui | kagent | Helm (kagent) | | |
| substrate-crds, substrate, substrate-podcert | ate-system, podcertificate-controller-system | Helm | `1.0.0-rc1` | `atenetRouter.ingressAllowedSPIFFEIDs` was extended by a ConfigMap replace. rustfs holds snapshots on a 1Gi PVC. |
| tailscale-operator | tailscale | Helm | `1.104.1` | ProxyGroup `kagent-ingress`. Ingresses: `kagent`, `kagent-api`, `agent-computer`, `agentshield` (the last is not carried over). |
| agentshield | agentshield-system | Helm | `0.1.0` | Own Postgres StatefulSet, PVC 5Gi. **Not carried over** (user, 2026-11-15): not in git, not in green. Blue keeps it until blue is retired. |
| metallb | metallb-system | kubectl | `v0.15.3` | Pool `172.18.255.0-231`; only `istio-ingressgateway` uses it. |
| istio (istiod, ingressgateway) | istio-system | Helm, release not listed | `1.31.1` | Installed 2026-11-14; no namespace has injection on. **Kept** (user, 2026-11-15). |
| langfuse-otel | observability | kubectl | otel contrib `0.141.0` | Secret `langfuse-otel`. |
| grafana, prometheus | kagent | kubectl, Istio's sample addons (grafana chart 9.2.2, `prom/prometheus:v3.4.1`) | | Grafana **kept**. Prometheus is **replaced by VictoriaMetrics** in local and green (user, 2026-11-15, §5.8). Blue keeps Prometheus until it is retired. |
| kagent-default, github-mcp-proxy | kagent | kubectl | | Carried over. |
| pi-bot `deploy/*.yaml` | kagent | kubectl | | egress, ModelConfigs, Claude proxy, skills sandbox, agent computer and its Ingress |
| mcp-desktop demo | kagent | kubectl, from git-ignored `tmp/mcp-desktop-demo` | | SandboxTemplate patched to a local image by digest |
| Harnesses, pre-existing Agents, RemoteMCPServers, EgressPolicies | kagent | kubectl / UI | | `pi-go` Harness carries `PI_MODEL` |
| pi-bot roster (22 Agents, 44 schedules) | kagent | `pibot-sync` | | stays with `pibot-sync` |
| local-path-provisioner | local-path-storage | kind | | comes with every kind cluster |
| kubescape namespace | kubescape | | | empty, left out |

The host has 15 GB of RAM. 10 GB is in use and about 4 GB is available (`free -g`). The cluster uses about 6.3 GB of that.

## 2. Goals and non-goals

See [brief.md](brief.md). In short:
- Everything is in git and Argo CD applies it.
- Two kind clusters, `blue` and `green`, with a scripted cutover and rollback.
- **Tested first on a local kind cluster on the Mac** (slot `local`, §5.9) before anything changes on k3s (user, 2026-11-15).
- The hand-made drift becomes values.
- No version changes in this spec, except Prometheus → VictoriaMetrics, which the user asked for. No Secrets in git, and the roster stays with `pibot-sync`.

## 3. Behaviour

- **Steady state:** one slot is **live**. It owns the tailnet names (`kagent`, `kagent-api`, `agent-computer`, `argocd`), and its schedules run. The other slot is absent, or stopped (`docker stop`) and kept for rollback.
- **Building green:**
  1. Run `make green-up`, which creates the kind cluster and installs Argo CD.
  2. Argo CD syncs `deploy/argocd/clusters/green`.
  3. Green comes up **idle**: names suffixed `-green` (`kagent-green.example.ts.net`), schedules paused, and the agent computer off.
  4. PiBot can point at it from Settings to test it.
- **Cutover** (`cmd/pibot-bg cutover`, each step printed and confirmed):
  1. Pause blue's schedules and record which were active.
  2. Dump blue's kagent database and restore it into green (§5.5).
  3. Commit `live: true` for green and push. Wait until every green Ingress is advertising the shared name (§5.4a). Blue still serves, because its devices are older.
  4. Commit `live: false` for blue and push. Clients fail over to green.
  5. Resume in green the schedules that were active in blue.
  6. Smoke test with `pibot-probe -ask chief-of-staff` on the live name.

  The expected outage is none, or a few seconds of reconnects (inferred; measured in the rehearsal). Chats started between steps 1 and 4 still land in blue and aren't in green's copy; the app's own requests are short, so the window is the time steps 2 to 4 take.
- **Rollback:** the same steps with the slots swapped. Chats and runs made in green after the cutover are lost unless step 2 is run backwards.
- **After the cutover:** blue is stopped with `docker stop kagent-control-plane` and kept 7 days, then deleted (`kind delete cluster`). Both steps need the user's OK.

## 4. Repository layout

```text
deploy/argocd/
  bootstrap/
    argocd-values.yaml        # argo-cd chart 10.18.0 (Argo CD v3.6.1, станом на 11/2026): non-HA, no dex, no notifications
    kind-blue.yaml            # the existing cluster's kind config, for reference and rebuilds
    kind-green.yaml           # same feature gates and runtime config, name kagent-green
    kind-local.yaml           # same, name pibot-local, for OrbStack on the Mac (§5.9)
  clusters/
    blue/
      root.yaml               # app-of-apps Application, path clusters/blue
      slot.yaml               # slot: blue, live: true, suffix: "-blue"
      kustomization.yaml      # the ApplicationSet + slot values
    green/                    # same, slot: green, live: false
    local/                    # slot: local, live: false (never live), on the Mac
  components/
    <name>/
      app.yaml                # source: OCI chart or a manifest path; sync wave
      values.yaml             # Helm values shared by both slots
      values-blue.yaml        # per-slot overrides (tailnet names, MetalLB range)
      values-green.yaml
  appset.yaml                 # ApplicationSet: git files generator over components/*/app.yaml × slot
deploy/*.yaml                 # unchanged; the pibot-manifests component points at them
deploy/agent-computer/        # mcp-desktop demo manifests moved into git (out/deploy.yaml, reviewed)
deploy/cluster/               # foreign kagent objects (Harnesses, pre-existing Agents, RemoteMCPServers, EgressPolicies), exported
```

### 4.1 Components and sync waves

| Wave | Component | Source |
|---|---|---|
| -2 | `metallb` | upstream chart `metallb/metallb 0.15.3`; the pool from values, `172.18.255.0-115` blue / `.116-231` green |
| -2 | `kagent-crds`, `substrate-crds` | OCI charts exported from the release (§5.2); `ServerSideApply=true`, `Replace=false`, never pruned |
| -1 | `substrate-podcert`, `tailscale-operator`, `istio` (base + istiod + gateway 1.31.1) | exported OCI / upstream charts |
| 0 | `substrate` | exported chart; values include the agent-computer-proxy SPIFFE id |
| 0 | `kagent-postgresql` | manifest from `cluster-export` |
| 1 | `kagent` | exported chart; values include `controller.sandboxes.guestImage` |
| 2 | `observability` (langfuse-otel, plus the spec 105 transform once approved) | manifests |
| 2 | `grafana` (upstream chart 9.2.2, same values as Istio's addon, datasource → VictoriaMetrics), `victoria-metrics` (local, green), `prometheus` (blue only, adopted as is) | upstream charts |
| 3 | `cluster-objects` (`deploy/cluster/`), `pibot-manifests` (`deploy/*.yaml`), `agent-computer` (`deploy/agent-computer/`) | git paths |
| — | roster Agents and schedules | `pibot-sync -apply` against the slot, run by `pibot-bg` |

## 5. Design

### 5.1 Argo CD

- **One per cluster**, in `argocd`, from the `argo-cd` Helm chart 10.18.0 (appVersion v3.6.1). Bootstrapped once with `helm install`. After that it manages itself through `components/argocd`.
- Each cluster's root Application syncs only `clusters/<slot>`. The ApplicationSet renders `components/*` with that slot's values.
- **Sync policy:**
  - `automated` with `selfHeal` for components this repo creates.
  - **Manual** for components adopted from the live blue cluster, until their first diff is empty (§7).
  - **Prune is off everywhere**, matching AGENTS.md §4 ("never delete").
  - `ignoreDifferences` for fields the app changes at run time:
    - Agent labels `pi-bot/group`, `pi-bot/avatar`, `pi-bot/pinned`.
    - The `agent-computer-web-egress` EgressPolicy, which the proxy owns.
    - The `mcp-desktop` Service selector during a rollback.
- **Git:**
  - Repo: `ssh://dimetron@mac-studio.example.ts.net:2222/dimetron/pi-bot.git`, branch `main`, paths under `deploy/`.
  - Access: a read-only deploy key in Secret `argocd/repo-pi-bot`, created out of band. `backup/` is git-ignored, so Argo never sees it.
  - Inferred: pods in kind reach the tailnet through the host's NAT. Plan step 1 checks it.
- **Charts:** the kind registry, `kind-registry:5000` inside the docker network and `localhost:5001` from the host, as OCI (`enableOCI`, plain HTTP, `insecure: true`).
- **UI:** a Tailscale Ingress `argocd` (live) or `argocd-<slot>` (idle). Log in as admin with the generated password, which is read with `kubectl` and never printed in a log. Dex is off.

### 5.2 Charts that exist only as Helm releases

The kagent dev chart can't be fetched or rebuilt at its exact commit. Helm keeps the full chart in each release Secret (`sh.helm.release.v1.<name>.v<rev>`, base64 + gzip JSON).

`go run ./scripts/chart-export -release kagent -n kagent` works like this:
1. Decodes the release Secret.
2. Writes `Chart.yaml`, `values.yaml`, `templates/` and `crds/`.
3. Runs `helm package`, then `helm push oci://localhost:5001/charts`.

It does the same for kagent-crds, substrate, substrate-crds and substrate-podcert; tailscale-operator comes from its public repo. The tool prints only file names and the chart digest, never values.

User-supplied values come from `helm get values` and are reviewed before commit. Any secret-looking key is replaced by a `existingSecret`-style reference, or listed in §6.

### 5.3 Drift becomes values

- `kagent`: `controller.sandboxes.guestImage: localhost:5001/kagent-dev/kagent/sandbox-guest@sha256:f3391bee…`.
- `substrate`: `atenetRouter.ingressAllowedSPIFFEIDs` gets `spiffe://cluster.local/ns/kagent/sa/agent-computer-proxy` added.
- `pi-go` Harness (in `deploy/cluster/`): `PI_MODEL=deepseek-v4.1-flash:cloud` until the pi-go fix ships.
- `mcp-desktop` SandboxTemplate: the local image digest and `egressPolicyRefs`. Re-rendering the demo can't undo them any more.

### 5.4 Slot values

`slot.yaml` holds `slot`, `live` and `suffix`. The components use them for:
- **Tailscale Ingress hosts:** every slot always has `kagent<suffix>`, and the live slot also has `kagent`. The same goes for `kagent-api`, `agent-computer` and `argocd`. One Ingress per name keeps the two lifecycles apart (§5.4a).
- **tailscale-operator:** hostname `tailscale-operator-<slot>`. ProxyGroup `kagent-ingress` in blue (unchanged) and `kagent-ingress-green` in green, both with `tailscale.com/share-acme-account: "true"`. Both clusters use the same `operator-oauth` Secret.
- **MetalLB:** a disjoint range per slot on the shared `kind` docker network.
- **agent-computer-proxy:** replicas 0 when idle.

### 5.4a Tailscale: one Service, two clusters

The four tailnet names are already **Tailscale Services**, not devices. Each Ingress has `ingressClassName: tailscale` and `tailscale.com/proxy-group: kagent-ingress`, and the ProxyGroup `kagent-ingress` runs 2 replicas. That makes a cutover with no outage possible. Checked 2026-11-15 in the docs ([multi-cluster ingress](https://tailscale.com/docs/kubernetes-operator/ingress/multi-cluster), [route selection](https://tailscale.com/docs/features/route-selection)) and in the operator source at v1.104.1 (`cmd/k8s-operator/ingress-for-pg.go`).

**Co-ownership.** The same Ingress host in two clusters registers both clusters' proxy pods as backends of one Service (multi-cluster guide). In the source:
- Each operator adds an `OwnerRef{OperatorID}`, its own device's stable ID, to the Service's `tailscale.com/owner-references` annotation.
- A second operator appends itself. It refuses only if the first owner is a `ProxyGroup` resource, which is the L4 Service mode, not Ingress.
- **Deleting an Ingress** removes only that operator's ref and stops its pods advertising. The Service, its MagicDNS name and its address stay as long as another owner is left. Only the last owner deletes it.

**Which cluster gets traffic.** With the default tailnet route selection (active-passive, every plan), clients use "the eligible connector that joined the tailnet first", then the next oldest. Blue's devices are older, so **while both advertise, traffic stays on blue**, and it moves to green the moment blue stops advertising. Regional routing and MagicRoute need Premium or Enterprise, and the setting is tailnet-wide; neither is needed here. There is no per-cluster weight.

**What this design does with it:**
- **Shared names only on the live slot.** Green always has its `-green` names. It adds the shared hosts (`kagent`, `kagent-api`, `agent-computer`, `argocd`) only at cutover. An idle green never takes traffic as blue's failover with a stale database.
- **Cutover order** (§3, steps 3–4 swapped):
  1. Commit `live: true` for green.
  2. `pibot-bg` waits until each green Ingress reports a hostname. The operator sets `status.loadBalancer` only once a pod is advertising.
  3. Commit `live: false` for blue.
  4. Clients fail over to green, which is already serving.

  Expected outage: none, or a few seconds of client reconnects (inferred; the rehearsal measures it).
- **Distinct device names.** ProxyGroup `kagent-ingress-<slot>` and operator hostname `tailscale-operator-<slot>`, so devices don't collide. ProxyGroup names are per cluster, so blue keeps `kagent-ingress`; renaming it would re-create the devices.
- **Same OAuth client, same tags.** Both operators use Secret `operator-oauth` and the default `tag:k8s` / `tag:k8s-operator`. The tailnet policy's `autoApprovers` already let `tag:k8s` advertise the Services blue uses today, so it needs no change. Inferred: one OAuth client serving two operators isn't documented either way. Each operator still gets its own device and `OperatorID`, which is all the owner logic keys on. Plan step 1 checks it.
- **Certificates.** Each cluster keeps a TLS Secret per name in `tailscale` (`kagent.example.ts.net`, …). Let's Encrypt allows 5 duplicate certificates per week for the same hostname across clusters. To spend none, `pibot-bg secrets-copy` also copies these 4 cert Secrets into green before green takes the shared names, and `tailscale.com/share-acme-account: "true"` is set on both ProxyGroups. Inferred: the green proxies use the copied cert until renewal. If not, one issuance per name is still within the limit; repeated rehearsals are the risk, so they use the `-green` names only.
- **Rollback** is the same swap: blue adds its shared hosts back (it is older, so it takes traffic again at once), then green drops them.
- **Clients:** Services need Tailscale 1.86 or newer on the Mac and the phone; 1.94 and newer need no `--accept-routes`.

Not confirmed: the exact failover delay on clients, and whether the proxies reuse a copied cert.

### 5.5 Data

- **kagent Postgres** (sessions, tasks, schedules, checkpoints, and probably Substrate's tables):
  1. `pibot-bg db-move` runs `pg_dump -Fc` in blue's Postgres pod and streams it to `pg_restore` in green's.
  2. Green's kagent controller and Substrate are scaled to 0 for the restore. They start again afterwards and run their own migrations.
  3. For the rehearsal, the versions are the same, so the migrations do nothing.
- **rustfs snapshots are not moved.** Sessions open in green with a cold actor. Files a session wrote to its sandbox `/data` are gone, which already happens at the sandbox TTL. Inferred: the restored rows point to snapshots green doesn't have, so actors start fresh. The rehearsal checks this.
- **Schedules:**
  - Green's schedules come in with the database, but `pibot-bg` pauses all of them right after the restore.
  - At cutover it resumes exactly the set that was active in blue, from the list saved in step 1.
  - `pibot-sync` never flips `paused`, so it stays out of the way.

### 5.6 Secrets

None are in git. `pibot-bg secrets-copy -from kind-kagent -to kind-kagent-green` copies a fixed list:
1. It reads each Secret with `kubectl get -o json` through `os/exec` (no client-go, staying inside the §3 dependency budget).
2. It keeps only `data`, `type`, name and namespace.
3. It applies the result with `kubectl apply -f -` on stdin.

Values never touch disk or the terminal. The list:

| Namespace | Secrets |
|---|---|
| kagent | `exa-mcp-token`, `github-mcp-proxy-gateway-token`, `github-mcp-token`, `kagent-ollama-cloud`, `linear-mcp-token`, `mcp-desktop-auth`, `tavily-mcp-token`, `kagent-postgres-owner`, `kagent-postgres-readwrite` |
| observability | `langfuse-otel` |
| tailscale | `operator-oauth`; the TLS Secrets `kagent.example.ts.net`, `kagent-api.…`, `agent-computer.…` (to save Let's Encrypt issuances, §5.4a) |
| ate-system | `substrate-postgres-owner`, `substrate-postgres-readwrite` |
| argocd | `repo-pi-bot` (deploy key, created by hand once per cluster) |

Some Secrets are **not copied**. Substrate generates its identity and MITM CAs per cluster (`actor-id-*`, `egress-mitm-ca-pool`). Sandboxes read the gateway CA from `$SSL_CERT_FILE`, so a new CA works.

### 5.8 VictoriaMetrics instead of Prometheus

Blue's Prometheus and Grafana are Istio's sample addons:
- Prometheus is `prom/prometheus:v3.4.1` with Istio's scrape config.
- Grafana is chart 9.2.2 with the Istio dashboards and a datasource named `Prometheus` at `http://prometheus:9090`.

In local and green:
- **`victoria-metrics` component:** upstream chart `victoria-metrics-single` 0.51.0 (VictoriaMetrics v1.156.0, станом на 11/2026), one `vmsingle` in `kagent`.
- **Scraping:** `vmsingle` does it itself (`-promscrape.config`), using the scrape jobs from blue's `prometheus.yml` unchanged. No vmagent, no operator.
- **Storage:** a 5Gi PVC with 30 days retention (inferred default; blue's Prometheus keeps 15 days on an emptyDir).
- **Grafana:** keeps the datasource name `Prometheus` (type `prometheus`), so the Istio dashboards work unchanged; only its URL changes to the vmsingle Service on port 8428. The `Loki` datasource has no Loki behind it and is dropped.
- **History:** blue's Prometheus history is not moved.
- **Inferred:** the Istio dashboards' PromQL runs on VictoriaMetrics' MetricsQL. The local test (§5.9) checks that each dashboard renders.

### 5.9 Local test cluster on the Mac (slot `local`)

Everything is proven on the Mac first; k3s changes only after the local test passes (user, 2026-11-15).

- **Cluster:** kind `pibot-local` on OrbStack, from `bootstrap/kind-local.yaml`, with the same node image, feature gates and runtime config as blue.
  - The Mac is arm64 like k3s, so the same images run.
  - Substrate runs sandboxes in gVisor (WorkerPool `gvisor`), not KVM, so it needs no `/dev/kvm`.
  - OrbStack has 8 GB today. Blue's cluster uses about 6.3 GB, so OrbStack's memory has to go up to 12 GB first (`orb config set memory_mib 12288`, on the user's OK).
- **Images and charts:**
  - A local `kind-registry` on `localhost:5001`, like k3s.
  - `make local-images` copies the images the manifests reference and the exported charts from the k3s registry with `crane copy` through an SSH tunnel. Digests are kept, so the manifests need no change.
- **Git:** local Argo CD pulls a branch from pi-bot `origin`, not `main` (`targetRevision` in `clusters/local/root.yaml`). Each change is a commit and a push, done only on the user's OK.
- **Tailscale:**
  - Only `-local` names (`kagent-local`, …). `live` is never true for this slot, so it can't take blue's traffic.
  - It does test the co-ownership path on one throwaway name, `bg-test`, served by a small echo Ingress in both local and blue: the owner list, failover when one side drops it, and the shared OAuth client.
- **Secrets:** `pibot-bg secrets-copy -to kind-pibot-local` copies the model key, the MCP tokens, `operator-oauth` and `langfuse-otel`. No TLS cert Secrets are copied, since local uses its own names.
- **No chat data on the Mac.**
  - Local starts with an empty database. `pibot-sync -apply` creates the roster with every schedule paused.
  - `db-move` is unit-tested with a fake runner and run for real only on k3s, blue to green. Chats stay on the k3s host (AGENTS.md §2).
- **Done when:**
  - Every Application is Synced and Healthy.
  - The second sync is a no-op.
  - chief-of-staff and pi-go answer through `kagent-local`.
  - A sandbox (the `skills` template) starts.
  - A schedule triggered by hand succeeds.
  - The Grafana Istio dashboards show data from VictoriaMetrics.
  - The `bg-test` failover works.
  - `kind delete cluster --name pibot-local` leaves nothing behind on the tailnet.

### 5.7 Failure modes

| Failure | Effect | Handling |
|---|---|---|
| Not enough RAM for both clusters | Pods are OOM-killed or evicted, and the host swaps | Green comes up idle: agent computer off, WorkerPool minimum. `pibot-bg` checks `free` first and refuses below 3 GB. |
| Adopted component renders a non-empty diff | Argo would change live blue objects | Manual sync until the diff is empty; the diff is reviewed with the user. |
| Green's operator won't co-own a Service | Green's Ingress has no hostname; blue keeps serving | `pibot-bg` stops before step 4. Operator log shows the owner error. |
| Green never starts advertising | Same as above | `pibot-bg` waits up to 5 min, then stops before step 4. Nothing has changed for clients. |
| Let's Encrypt duplicate limit (5/week/name) | A new cert for a shared name fails | Copy the cert Secrets; rehearse on the `-green` names only. |
| Argo CD can't reach the git host | No syncs; running objects are untouched | Argo shows the error. Clusters keep running. |
| Restore fails | Green has a partial DB | Drop and repeat. Blue is untouched and still holds the names. |
| Migration in a future upgrade isn't reversible | Rollback to blue loses green-era data | Called out in the upgrade spec, not here. |

## 6. Security and privacy

- **No Secrets in git**, and none are printed. The tools print names and digests only.
- **Argo CD in each cluster has cluster-admin**, like kagent-tool-server. Its UI is reachable only on the tailnet.
- **The git deploy key is read-only** and scoped to pi-bot.
- `backup/` stays git-ignored. Argo reads only `deploy/`, through each Application's path.
- **The database dump is streamed pod to pod** through the host and never written to the Mac. It holds private chat content (AGENTS.md §2).
- **Port 8083 stays cluster-internal** in both slots.

## 7. Test plan

- **Unit:** `chart-export` against a fixture release Secret (round trip, file list), and `pibot-bg` with a fake `kubectl` runner (secret copy never writes values to stdout or stderr; cutover order; refusing on low memory).
- **Render:** `helm template` / `kustomize build` for every component in both slots, then `kubectl apply --dry-run=server` against blue.
- **Adoption, blue:** Argo CD installed with every component on manual sync. Each Application's diff must be empty, or explained and agreed, before auto-sync is turned on. This is the main proof that git matches the cluster.
- **Rehearsal, green, same versions:**
  1. `make green-up`, then all Applications Healthy.
  2. `pibot-bg secrets-copy`, then `db-move`.
  3. The app on `kagent-green` lists all agents, opens an old chat, and gets a reply from chief-of-staff and pi-go.
  4. A schedule triggered by hand succeeds.
  5. The full cutover, then a rollback to blue, with the outage measured.

## 8. Rollout and rollback

Each step needs the user's OK (AGENTS.md §7):
0. **Backup, done 2026-11-15.**
   - Location: `~/k3s-backup-20261115/` on k3s, plus `~/k3s-backup-20261115.tgz`. Mode 0700/0600, host only. It holds private chats and every Secret, so it never goes to the Mac or git.
   - Contents:
     - Every listable resource (`namespaced/`, `cluster/`; events left out).
     - All Secrets (`secrets/`).
     - `helm get all` and values for the 7 releases.
     - The kind config and kubeadm.conf.
     - The earlier `/tmp` backups (`tmp-backups/`).
     - `pg_dumpall` of kagent's Postgres (sessions, tasks, `scheduled_run`) and agentshield's.
   - Earlier full exports: `~/k3s-backup-20261103/` and `~/kagent-backup-20261031/`.
1. Install Argo CD in blue, with every Application on manual sync. Rollback: `helm uninstall argocd`, which leaves the managed objects alone because prune is off.
2. Review the adoption diffs one component at a time, and turn on auto-sync where they are empty.
3. **Local test on the Mac (§5.9)**, done before steps 1 and 2 touch blue. Nothing on k3s changes until it passes.
4. Create green and rehearse.
5. Cut over. Rollback: §3.
6. Stop blue, then delete it after 7 days. agentshield and Prometheus go with it.

## 9. Open questions

Resolved by the user, 2026-11-15:
1. **istio:** kept.
2. **Grafana:** kept. **Prometheus:** replaced by VictoriaMetrics (§5.8). `kagent-default` and `github-mcp-proxy` are carried over.
3. **agentshield:** not carried over.
4. **Memory:** green starts without the agent computer (§5.7). The local test runs first (§5.9).

Open:
5. ~~Tailscale Services~~: resolved in §5.4a. Both clusters can co-own one Service, and failover gives a cutover without an outage. Still to verify in the rehearsal: one OAuth client for two operators, and reuse of a copied cert.
