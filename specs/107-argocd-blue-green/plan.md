# 107 plan: Argo CD and blue/green, local first

Updated: 2026-11-15
Design: [design.md](design.md) (Approved)

Each step ends with a check that proves it.

**OK** marks a step that changes something outside the repo: the Mac's OrbStack, git `origin`, or the k3s cluster. It waits for the user's go-ahead (AGENTS.md §7). Steps 1–9 touch nothing on k3s except reads and step 9's test name.

## Phase A: tools and manifests (repo only)

1. **`scripts/chart-export`** (Go):
   - Input: a Helm release Secret as JSON on stdin (`ssh k3s kubectl get secret sh.helm.release.v1.<name>.v<rev> -n <ns> -o json`).
   - Output: the chart directory (`Chart.yaml`, `values.yaml`, `templates/`, `crds/`, files).
   - It never writes the release's user-supplied `config`. It prints only paths and a SHA-256 of the packaged chart.
   - **Check:**
     - Unit test on a fixture Secret built in the test: round trip, `config` absent.
     - For kagent, `helm template` of the export with blue's values equals `helm get manifest`.
   - **Done 2026-11-15.** All six releases (kagent-crds, kagent, substrate-crds, substrate, substrate-podcert, tailscale-operator) render the same objects as `helm get manifest`; only trailing blank lines differ. The comparison ran on k3s, so release values never left the host (exports in `/tmp/chartx`, mode 0700).
     - kagent's subchart `kagent-tools` 0.3.0 comes back with `helm dependency build`.
     - Helm drops the disabled `oauth2-proxy` from the stored Chart.yaml but keeps it in Chart.lock, so the tool leaves out a lock that doesn't match.
2. **`scripts/cluster-export`** (Go):
   - Reads the `namespaced/` and `cluster/` YAML from the 2026-11-15 backup (`ssh k3s cat`).
   - Selects the objects not owned by Helm, kagent or Argo.
   - Strips `status`, `metadata.{uid,resourceVersion,generation,creationTimestamp,managedFields,ownerReferences}` and `last-applied-configuration`.
   - Writes one file per component under `deploy/cluster/`, `deploy/agent-computer/` and `deploy/argocd/components/*/manifests/`.
   - Secrets are never read.
   - **Check:**
     - Unit test on fixtures.
     - `kubectl apply --dry-run=server` against blue, read-only, which reports "unchanged" or a diff to review.
   - **Done 2026-11-15.** 68 files and 0 changed objects: `kubectl diff` against blue reports no difference for any of the 14 output folders.
     - **Folders:** `deploy/cluster` (40 kagent objects), `cluster/workloads` (`github-mcp-proxy`, workflow and fixture ConfigMaps), `agent-computer` (4), and `components/*/manifests` for istio (45), metallb (27), metrics-server (9), grafana, prometheus, kagent-postgresql, observability, namespaces, substrate, `tailnet` (the `kagent` and `kagent-api` Ingresses) and tailscale-operator (the ProxyGroup).
     - **Stripped:**
       - server fields and `last-applied-configuration`;
       - Service `clusterIP`s and PVC `volumeName`;
       - webhook and CRD-conversion `caBundle`, which istiod and metallb inject per cluster.
     - **Checked by hand:** no inline credentials. RemoteMCPServer headers all use `valueFrom`.
     - **Changes from the design:**
       - metrics-server joined as its own component; it was installed by hand into `kube-system`.
       - `kagent-default` is owned by kagent, so it isn't exported.
       - Istio and MetalLB come from these exported manifests, not from upstream charts, because only the exports give an empty diff. Moving them to charts is a later change.
     - **Fixed along the way:** yaml.v3 drops a leading newline in nested block strings, and its `Node.Encode` round-trips through text. The tool therefore builds the node tree itself (`toNode`), with a test.
3. **`cmd/pibot-bg`** (Go), subcommands `secrets-copy`, `db-move`, `schedules {save,pause,resume}`, `wait-ingress` and `cutover`. It drives `kubectl` and the kagent API through a runner interface.
   - **Check:** unit tests with a fake runner:
     - No Secret value appears on stdout, stderr or disk.
     - The cutover runs in order and stops at the first failure.
     - It refuses when the host has less than 3 GB free.
     - `resume` touches only the saved set.
4. **`deploy/argocd/`:**
   - `bootstrap/argocd-values.yaml` (chart 10.18.0) and the kind configs `blue`, `green`, `local`.
   - The ApplicationSet, `clusters/{blue,green,local}`.
   - A component folder for each row of design §4.1, including `victoria-metrics` (0.51.0) and `grafana` (9.2.2) per §5.8, and Istio 1.31.1 (`base`, `istiod`, `gateway`).
   - Values carry the §5.3 drift fixes.
   - **Check:** a Go test (`deploy/argocd/render_test.go`) that runs `helm template` / `kustomize build` for every component × slot, when the tools are on PATH, and checks that:
     - every `app.yaml` has a wave;
     - no Secret kind is rendered from git;
     - the local and green slots render no shared tailnet name;
     - blue renders the same Ingress hosts as today.
   - **Step 3 done 2026-11-15.** `internal/bluegreen` + `cmd/pibot-bg`, tested with a fake runner (`-race`). `pibot-bg memory -ssh k3s` reports 8162 MiB available.
   - **Step 4 done 2026-11-15.** `go test ./deploy/argocd` renders 19 Applications for blue, 19 for green and 18 for local, and every check passes.
     - Blue's chart values are its `helm get values`, minus the inline `providers.ollama.apiKey`, plus the two drift fixes.
     - Rendered on k3s and diffed against blue:
       - the controller ConfigMap and the atenet router allow-list now match;
       - left over: one checksum annotation on `kagent-controller`, which means one restart at adoption, plus a space in the router list and Helm labels on one CRD.
     - The slot chart renders blue's ProxyGroup, MetalLB pool, L2Advertisement and the three Ingresses with 0 diff.
     - **Changes from the design:**
       - **Charts live in git** (`deploy/argocd/charts/`, 1.4 MB, subchart `kagent-tools-0.3.0.tgz` included), not in an OCI registry. It is one moving part less, and Argo reads them from the same repo.
       - **App of apps is a small Helm chart** (`deploy/argocd/apps`) that renders one Application per component for the slot, not an ApplicationSet. `slots:` limits a component to some slots, and `slotOverrides` changes one.
       - **Slot-dependent objects** (Ingresses, ProxyGroup, MetalLB pool) are one chart, `components/slot/chart`.
       - **Blue keeps `suffixed: false`**: no `-blue` names until they're wanted, so adopting blue adds only the `argocd` name.
       - **MetalLB ranges:** blue keeps `172.18.255.0-231`, green gets `.232-.254`, and local gets `192.168.97.200-250` (OrbStack's `kind` network).
       - **Grafana for green and local** is a kustomize overlay on blue's manifests, changing only the datasource URL.
       - **Argo CD manages itself later**, not in this change. It is installed with `helm install` from `bootstrap/argocd-values.yaml`.

## Phase B: local cluster on the Mac

5. **OK.** Raise OrbStack's memory to 12 GB. Create `kind-registry` on `localhost:5001` and kind `pibot-local` from `kind-local.yaml`.
   - **Check:**
     - `kubectl --context kind-pibot-local get nodes` shows Ready.
     - A test pod reaches `mac-studio.example.ts.net:2222` (git) with `nc -z`.
   - **Done 2026-11-15.**
     - The user raised OrbStack to 16 GB.
     - `kind-registry` (`registry:2`, `127.0.0.1:5001`) is on the `kind` network, with the node's containerd `certs.d` pointing at it, the same recipe as k3s. The unrelated `ax-registry` container was left alone.
     - Node `pibot-local-control-plane` is Ready on v1.35.0.
     - From a pod: a pull from `localhost:5001` works, the git host's :2222 is reachable over the tailnet, MagicDNS resolves, and k3s :22 answers.
6. Images and charts into the local registry:
   - `make local-images`: `crane copy` of every image ref the rendered manifests use, plus the exported charts, through an SSH tunnel to the k3s registry.
   - **Check:** every digest in the rendered manifests resolves in `localhost:5001`.
7. **OK.** Commit the work on branch `feat/107-argocd` and push it to `origin`. Local Argo CD tracks that branch.
   - **Check:** `git ls-remote origin feat/107-argocd`.
8. **OK.** Bootstrap local:
   1. `helm install argocd` and the repo Secret, with a deploy key the user adds to the repo.
   2. `pibot-bg secrets-copy -to kind-pibot-local`.
   3. Apply `clusters/local/root.yaml`.
   4. Then `pibot-sync -url <kagent-local> -apply`, with all schedules paused.
   - **Check:** the design §5.9 "done when" list. The results go into `review.md`.
9. **OK, touches blue.** Run the `bg-test` co-ownership check (design §5.9): one echo Deployment and an Ingress `bg-test` in blue and in local.
   - **Check:**
     - The owner annotation lists both operators.
     - `curl https://bg-test.example.ts.net` keeps answering while blue's Ingress is deleted.
     - Then local's Ingress is deleted as well, and no `bg-test` Service is left.

## Phase C: k3s (after Phase B passes)

10. **OK.** Push the exported charts to the k3s registry. Install Argo CD in blue with every Application on manual sync.
    - **Check:** every Application shows a diff and none is synced.
11. **OK, per component.** Review the diffs with the user and turn on auto-sync where they are empty.
    - **Check:** two syncs in a row change nothing.
12. **OK.** Run `pibot-bg` memory check, then create green (agent computer off) and run the rehearsal from design §7.
13. **OK.** Cut over, then roll back, then cut over again. Measure the outage.
14. **OK.** Stop blue; delete it after 7 days.

After step 9 and after step 13: update the design to match what was built, run `egm-drift-report specs/107-argocd-blue-green`, and update `AGENTS.md` §4 and `docs/ARCHITECTURE.md`.
