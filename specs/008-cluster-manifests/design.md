# 008 Cluster manifests: `deploy/` hand-applied objects and `docs/TOOLS.md`

Status: Implemented
Updated: 2026-11-14
Covers:
- [`../../deploy/egress.yaml`](../../deploy/egress.yaml)
- [`../../deploy/sandbox-skills.yaml`](../../deploy/sandbox-skills.yaml)
- [`../../deploy/modelconfigs.yaml`](../../deploy/modelconfigs.yaml)
- [`../../deploy/claude-ollama-proxy.yaml`](../../deploy/claude-ollama-proxy.yaml)
- [`../../deploy/agent-computer-ingress.yaml`](../../deploy/agent-computer-ingress.yaml) (listed only; the agent computer is specified in [007](../007-agent-computer/design.md))
- [`../../docs/TOOLS.md`](../../docs/TOOLS.md) (reference for the `kagent-api` and `kagent-tool-server` MCP servers)
- [`../../internal/roster/roster.go`](../../internal/roster/roster.go) (`DefaultSettings.Egress` and `Agent.Egress`, the link between the roster and these manifests; the code itself is specified in [001](../001-roster-sync/design.md))

This is an as-built spec. It describes what the files say on 2026-11-14. It was written from the files only: the cluster was not contacted, so "live" statements are quoted from AGENTS.md or docs and marked as such. Where the manifests and the docs disagree, the manifests are documented and the disagreement is in section 9.

## 1. Context and problem

[001](../001-roster-sync/design.md) covers `deploy/roster.yaml`, which `pibot-sync` applies through the kagent API. It deliberately does not manage `Harness`, `ModelConfig`, `RemoteMCPServer`, `EgressPolicy` or `Secret` objects: the roster only references them by name (001 §2). Those objects have to exist before an agent that names them is Ready.

Five files in `deploy/` (besides `roster.yaml`) hold the pi-bot-owned part of that infrastructure. They are applied by hand with `kubectl` (AGENTS.md §3 layout, §7), not by any tool in this repo. They exist because of four needs:

- **Network access for agents.** An actor reaches only the origins named by its `EgressPolicy` objects; other hostnames do not resolve (comment at `deploy/egress.yaml:1-3`, [`docs/ARCHITECTURE.md` §3a](../../docs/ARCHITECTURE.md)).
- **A model path for the coding agents.** kagent alpha17's Claude and Codex adapters do not accept the Ollama provider (AGENTS.md §5.0, `deploy/modelconfigs.yaml:5-7`).
- **A sandbox where Claude runs skills and code** away from its own actor (`deploy/sandbox-skills.yaml:1-5`).
- **A tailnet URL for the shared agent computer** (`deploy/agent-computer-ingress.yaml:1-7`).

`docs/TOOLS.md` is the reference for the two MCP servers the kagent Helm chart installs. Agents are given them through the roster, and the egress policies in this spec decide whether a BYO harness can reach them.

## 2. Goals and non-goals

Goals:

- List every object the five files define, with name, namespace, labels, and contents precise enough to recreate it.
- State which roster agents reference which object, and how the roster maps tools to egress policies.
- State what each file needs to exist beforehand, and how it is applied and rolled back.
- State what `docs/TOOLS.md` covers and how it is regenerated.

Non-goals:

- `deploy/roster.yaml` (see [001](../001-roster-sync/design.md)).
- The agent computer: its Deployment, Service, `RemoteMCPServer` and Secret are not in this repo's `deploy/` (see [007](../007-agent-computer/design.md)). Only the Ingress file is listed here (section 4.6).
- Objects that exist in the cluster but are not defined here: `github-egress`, `linear-egress`, `default-model-config`, `kagent-ollama-cloud`, the `RemoteMCPServer` objects, the Harnesses, WorkerPool `kagent-default`. They are listed as dependencies (section 4.7), not specified.
- Any automation of `kubectl apply`. No Makefile target, script or CI job applies these files (`Makefile` has no `kubectl` reference).
- Pruning. Nothing removes objects deleted from these files.

## 3. User-visible behaviour

The operator (the repo owner) applies a file by hand, and sees the standard `kubectl` output.

- **Apply, one file at a time**, from the repo root, dry run first (AGENTS.md §7; the header comment of every file except the Ingress shows the form):
  ```text
  kubectl apply --dry-run=server -f deploy/<file>.yaml
  kubectl apply -f deploy/<file>.yaml
  ```
  Use `kubectl diff -f deploy/<file>.yaml` before any apply to a live object, as AGENTS.md §7 requires. `deploy/modelconfigs.yaml` documents the same two steps (`deploy/modelconfigs.yaml:2`). The agent computer ingress file has no apply comment (`deploy/agent-computer-ingress.yaml`).
- **Order.** No file contains an ordering rule, but dependencies imply one (section 4.7): Secrets and pre-existing cluster objects first, then `egress.yaml`, then `sandbox-skills.yaml` (it references three policies), then `claude-ollama-proxy.yaml`, then `modelconfigs.yaml`, then `pibot-sync -apply`. `kubectl apply` of an object that names a missing Secret or policy is not rejected at apply time by anything in these files; the failure appears later as a not-Ready agent or sandbox (section 5).
- **What the operator sees afterwards (as recorded in AGENTS.md §4.2, §5.0, not re-observed here):** the `claude` and `codex` agents are Ready, and a smoke test in each ran shell commands in its sandbox. Claude created a sandbox from the `skills` template, ran `pip install`, fetched from `dl.k8s.io`, `get.helm.sh` and PyPI, and deleted the sandbox in about 18 s (AGENTS.md §5.0 "Claude's skills sandbox").
- **Reading `docs/TOOLS.md`.** A person or agent looks up which tool a server offers and whether it changes state. The state column is inferred from tool names (`docs/TOOLS.md:14-15`).

## 4. Design

Every object below is in namespace `kagent`. Every pi-bot-created object carries `app.kubernetes.io/part-of: pi-bot`, which is the label the roster sync uses to recognise its own objects (AGENTS.md §4). No file sets `metadata.annotations` except the Ingress.

### 4.1 `deploy/egress.yaml`: five `EgressPolicy` objects

Four lines of header comment (`deploy/egress.yaml:1-4`), then five YAML documents separated by `---`. All are `apiVersion: api.kagent.dev/v1alpha3`, `kind: EgressPolicy`, label `app.kubernetes.io/part-of: pi-bot`. Each has only `spec.destinations`, a list of `origin` entries. An origin grants its whole host and all paths (`deploy/egress.yaml:9-10`). There are no wildcards.

Policies are attached to an agent through `Agent.spec.egressPolicyRefs` (comment `deploy/egress.yaml:1-2`) and to a `SandboxTemplate` through its own `egressPolicyRefs` (section 4.2).

**`coding-downloads-egress`** (`deploy/egress.yaml:14`): 44 `https` origins, listed here in file order so the policy can be recreated.

| Group (comment in file) | Origins |
|---|---|
| GitHub release downloads (`github.com` itself is in `github-egress`) | `release-assets.githubusercontent.com` |
| Kubernetes | `dl.k8s.io`, `kubernetes.github.io`, `kubernetes-sigs.github.io` |
| kagent and Agent Substrate (images and OCI charts on ghcr.io) | `kagent.dev`, `ghcr.io`, `pkg-containers.githubusercontent.com` |
| agentgateway | `agentgateway.dev`, `cr.agentgateway.dev` |
| Helm | `get.helm.sh` |
| arkade installer | `get.arkade.dev` |
| arkade get: downloads not on github.com | `releases.hashicorp.com`, `mirror.openshift.com`, `storage.googleapis.com`, `static.ampcode.com`, `releases.crossplane.io`, `packages.konghq.com`, `gitlab.com`, `dl.influxdata.com`, `cache.agilebits.com`, `opencode.ai` |
| arkade install: Helm chart repositories | `argoproj.github.io`, `bitnami-labs.github.io`, `charts.bitnami.com`, `charts.cockroachdb.com`, `charts.crossplane.io`, `charts.gitlab.io`, `charts.jenkins.io`, `charts.jetstack.io`, `charts.konghq.com`, `confluentinc.github.io`, `crossplaneio.github.io`, `dl.gitea.io`, `falcosecurity.github.io`, `grafana.github.io`, `inlets.github.io`, `kumahq.github.io`, `kyverno.github.io`, `open-policy-agent.github.io`, `openfaas.github.io`, `portainer.github.io`, `prometheus-community.github.io`, `traefik.github.io`, `twuni.github.io` |

The comment says the list is the same as pi-go's `pi-go-devtools-egress` (dimetron/pi-go#472) plus the GitHub release-assets host (`deploy/egress.yaml:6-8`). `storage.googleapis.com` and `gitlab.com` are whole-host grants and are broader than the project names suggest.

**`kagent-mcp-egress`** (`deploy/egress.yaml:81`): two plain-HTTP in-cluster origins, `http://kagent-tools.kagent.svc.cluster.local:8084` (the `kagent-tool-server` MCP) and `http://kagent-controller.kagent.svc.cluster.local:8083` (the `kagent-api` MCP). Intended for BYO harnesses (pi-go) "whose policy is what authorises the call" (`deploy/egress.yaml:74-77`).

**`package-registries-egress`** (`deploy/egress.yaml:94`): `https://pypi.org`, `https://files.pythonhosted.org`, `https://registry.npmjs.org`. Used by the skills sandbox.

**`kagent-api-egress`** (`deploy/egress.yaml:111`): one origin, `http://kagent-controller.kagent.svc.cluster.local:8083`. It exists so an agent can have the controller MCP without `kagent-tools`, whose MCP is unauthenticated and runs as cluster-admin (`deploy/egress.yaml:104-107`).

**`mcp-desktop-egress`** (`deploy/egress.yaml:127`): one origin, `http://mcp-desktop.kagent.svc.cluster.local:8080`, with
```yaml
authentication:
  header: Authorization
  secretKeyRef:
    name: mcp-desktop-auth
    key: authorization
```
The gateway puts the Bearer value from the Secret into the `Authorization` header, so the value never enters the sandbox. Only BYO harnesses (pi-go) need this policy; the managed harnesses (claude, codex) get the credential from the `RemoteMCPServer`'s `headersFrom` (`deploy/egress.yaml:119-123`). The Secret key here is `authorization`. Secret `mcp-desktop-auth` was created on 2026-11-14 with two keys, as recorded by the orchestrator (not re-observed here): `token` (the raw value, mounted into the desktop pod; the key the Ingress comment and AGENTS.md name) and `authorization` (`Bearer <token>`, injected by the egress gateway). The two references are consistent.

### 4.2 `deploy/sandbox-skills.yaml`: one `SandboxTemplate`

`kind: SandboxTemplate`, `apiVersion: api.kagent.dev/v1alpha3`, name `skills`, label `app.kubernetes.io/part-of: pi-bot`.

| Field | Value |
|---|---|
| `spec.workload.image` | `docker.io/library/python:3.13-bookworm@sha256:cc55e4ded9c95f6ce2133b3d096db43f214d280c2a8af65d83e246c8fa7d168c` (digest-pinned; Debian bookworm with Python 3.13, pip, git, curl, wget, build tools) |
| `spec.env` | `HOME=/data`, `PIP_DISABLE_PIP_VERSION_CHECK="1"` |
| `spec.substrate.workerPoolRef.name` | `kagent-default` |
| `spec.substrate.snapshotPolicy.location` | `s3://ate-snapshots/skills` |
| `spec.egressPolicyRefs` | `github-egress`, `coding-downloads-egress`, `package-registries-egress` |

kagent replaces the image's entrypoint with its sandbox guest (process and file API on port 80, workspace `/data/workspace`). This requires the controller's `sandboxes.guestImage` to be digest-pinned, which was set on 2026-11-14 by editing ConfigMap `kagent/kagent-controller` (AGENTS.md §4.2 area, line 126-128; the header comment cites §4.2).

Who uses it: agents that have the `kagent-api` tools call `create_sandbox` with template `skills`. In the roster that is `claude` only (`deploy/roster.yaml:942`; its system prompt describes the flow). `docs/TOOLS.md:39` lists `skills` and a second template `mcp-desktop` (not in this repo's `deploy/`).

### 4.3 `deploy/modelconfigs.yaml`: two `ModelConfig` objects

Both: `apiVersion: api.kagent.dev/v1alpha3`, `kind: ModelConfig`, label `app.kubernetes.io/part-of: pi-bot`, model `deepseek-v4.1-flash`, API key from Secret `kagent-ollama-cloud`, key `OLLAMA_API_KEY` (Secret not defined here; it pre-exists and is created out of band, `deploy/modelconfigs.yaml:3`).

| | `codex-ollama` | `claude-ollama` |
|---|---|---|
| `spec.provider` | `OpenAI` | `Anthropic` |
| `spec.apiKeySecret` / `apiKeySecretKey` | `kagent-ollama-cloud` / `OLLAMA_API_KEY` | same |
| provider block | `openAI: {apiFormat: responses, baseUrl: https://ollama.com/v1}` | `anthropic: {baseUrl: http://claude-ollama-proxy.kagent.svc.cluster.local:8080}` |
| Used by roster agent | `codex` (`modelConfig: codex-ollama`, `deploy/roster.yaml:958`) | `claude` (`modelConfig: claude-ollama`, `deploy/roster.yaml:939`) |

Why two new objects rather than `default-model-config`: the Claude adapter accepts only Anthropic, Bedrock and AnthropicVertexAI, and the Codex adapter only OpenAI (Responses) and Bedrock (`deploy/modelconfigs.yaml:5-7`). The file records that `POST https://ollama.com/v1/responses` with Bearer auth was verified for `deepseek-v4.1-flash` on 2026-11-14 (`deploy/modelconfigs.yaml:10-11`).

Alternative documented in a comment, not applied: real Anthropic models. Create Secret `anthropic-api-key` (key `ANTHROPIC_API_KEY`) out of band, then change `claude-ollama` to model `claude-opus-5-5`, `apiKeySecret: anthropic-api-key`, `apiKeySecretKey: ANTHROPIC_API_KEY`, and no `anthropic.baseUrl` (`deploy/modelconfigs.yaml:32-35`). Because `model: claude-opus-5-5` appears only in a comment, it is inferred, not verified.

### 4.4 `deploy/claude-ollama-proxy.yaml`: ConfigMap, Deployment, Service

Three documents, all named `claude-ollama-proxy`, namespace `kagent`, labels `app.kubernetes.io/name: claude-ollama-proxy` and `app.kubernetes.io/part-of: pi-bot` (the Deployment's pod template carries both labels as well).

Problem it solves: kagent alpha17 sends the Anthropic key as `x-api-key` (the Substrate gateway injects it from the ModelConfig Secret), and `ollama.com` accepts only `Authorization: Bearer`; both were verified 2026-11-14 (`deploy/claude-ollama-proxy.yaml:3-5`). The proxy rewrites the header and forwards. It holds no secret and does not log (`access_log off`).

**ConfigMap**, key `default.conf`, an nginx `server` block:

| Location | Behaviour |
|---|---|
| listen | `8080` |
| `= /healthz` | `200 "ok\n"` |
| `/v1/` | `proxy_pass https://ollama.com`; `proxy_ssl_server_name on`; `Host: ollama.com`; `Authorization: "Bearer $http_x_api_key"`; `x-api-key: ""` (cleared); HTTP/1.1 with `Connection: ""`; `proxy_buffering off` (replies stream as server-sent events); `proxy_read_timeout 900s`; `client_max_body_size 64m` |
| `/` (everything else) | `404` |

The comment says Claude Code calls `/v1/messages` and `/v1/messages/count_tokens`.

**Deployment:** 1 replica, selector `app.kubernetes.io/name: claude-ollama-proxy`, `automountServiceAccountToken: false`, pod `securityContext` `runAsNonRoot: true` and `seccompProfile: RuntimeDefault`. One container `nginx`, image `nginxinc/nginx-unprivileged:1.29-alpine` (a tag, not a digest), port `8080` named `http`, readiness probe `httpGet /healthz` on `http` (no liveness probe), resources `requests` `cpu: 10m` `memory: 16Mi`, `limits` `memory: 64Mi` (no CPU limit), container `securityContext` `allowPrivilegeEscalation: false` and `capabilities.drop: [ALL]`. The ConfigMap is mounted read-only at `/etc/nginx/conf.d`.

**Service:** ClusterIP (default), selector `app.kubernetes.io/name: claude-ollama-proxy`, port `http` 8080 to targetPort `http`. In-cluster URL `http://claude-ollama-proxy.kagent.svc.cluster.local:8080` is the `claude-ollama` `baseUrl`.

The proxy is reached only through that URL. There is no EgressPolicy for it in this repo: kagent adds the model `baseUrl` origin to an agent's allowed set itself ([`docs/ARCHITECTURE.md` §3a](../../docs/ARCHITECTURE.md), "origins kagent adds itself"). That is a documented claim, not checked here.

### 4.5 `docs/TOOLS.md`

A reference page, not a manifest. It lists every tool of the two MCP servers that the kagent chart installs, taken from `status.discoveredTools` of the live `RemoteMCPServer` objects on 2026-11-14 (kagent v1.0.0-alpha17-76). Regeneration command (`docs/TOOLS.md:11`):
```text
ssh k3s 'kubectl -n kagent get remotemcpservers.api.kagent.dev kagent-api kagent-tool-server -o json'
```

| | `kagent-api` | `kagent-tool-server` |
|---|---|---|
| Endpoint | `http://kagent-controller.kagent.svc.cluster.local:8083/mcp` | `http://kagent-tools.kagent.svc.cluster.local:8084/mcp` |
| Runs as | the kagent controller (insecure auth: full kagent API) | ServiceAccount `kagent-tools`, bound to cluster-admin |
| Egress policy for BYO harnesses | `kagent-api-egress` | `kagent-mcp-egress` |
| In use by (per the doc) | claude, pi-go | pi-go |
| Tools | 18 (Substrate sandboxes, sessions, checkpoints) | 23 Kubernetes, 6 Helm, 5 Prometheus, 10 Kubescape, 13 Istio, 58 Cilium, 8 Argo Rollouts, 1 shell, 1 time, 1 MCP = 126 |

Counts are from the table rows in the doc and its section headings; they were not re-derived from the cluster.

Attach pattern (doc, `docs/TOOLS.md:23`): `AgentTemplate tools: [{mcp: {server: {kind: RemoteMCPServer, name: <name>}}}]`, or roster `tools: [kagent-api]`. `kagent-tool-server` is intentionally not in the roster allow-list (`knownTool` in `internal/roster/roster.go:73` has `tavily-mcp`, `exa-mcp`, `github-mcp`, `linear-mcp`, `kagent-api`, `mcp-desktop`), so a roster agent cannot be given it. pi-go got it by a direct patch of its AgentTemplate (AGENTS.md §5.0).

Notes the doc makes: neither server checks the caller; narrowing to read-only tools by listing tool names in the binding is enforced by the managed and Codex harnesses but not by Claude Code (`docs/TOOLS.md:30-31`); `create_sandbox` says "No network egress is currently allowed", which the doc calls out of date because a sandbox gets its template's policies (`docs/TOOLS.md:41`).

### 4.6 `deploy/agent-computer-ingress.yaml` (listed only)

One `Ingress` (`networking.k8s.io/v1`) named `agent-computer`, namespace `kagent`, label `app.kubernetes.io/part-of: pi-bot`, annotation `tailscale.com/proxy-group: kagent-ingress`, `ingressClassName: tailscale`, one rule `/` (Prefix) to Service `mcp-desktop` port 8080, TLS host `agent-computer`. Resulting tailnet URL: `https://agent-computer.example.ts.net/`. Details, token handling and the Deployment behind it: [007](../007-agent-computer/design.md).

### 4.7 Link between the roster and these manifests

`pibot-sync` renders `Agent.spec.egressPolicyRefs` from two inputs (`internal/roster/roster.go:226-244`, [001 §4.4](../001-roster-sync/design.md)):

1. For each tool in the agent's `tools:` in order, the policy named by `DefaultSettings.Egress[tool]`. The map has exactly two entries: `github-mcp` to `github-egress`, `linear-mcp` to `linear-egress` (`roster.go:68`). Any other tool (`tavily-mcp`, `exa-mcp`, `kagent-api`, `mcp-desktop`) contributes nothing.
2. Then each entry of the agent's `egress:` list in order.

Duplicates are dropped, first occurrence kept. The field is omitted when the list is empty. The sync never reads `deploy/egress.yaml` and does not check that a named policy exists (001 §2).

Consequences, as built:

- Neither `github-egress` nor `linear-egress` is defined in `deploy/egress.yaml` (re-checked: the file has exactly the five policies in 4.1). They are pre-existing cluster objects, "not ours" (AGENTS.md §4). Every roster agent with `github-mcp` or `linear-mcp` therefore depends on objects this repo does not define. This confirms 001 open question at `specs/001-roster-sync/design.md:353`.
- `kagent-api` and `mcp-desktop` are not mapped. The managed `kagent` harness adds MCP-server origins itself (ARCHITECTURE §3a), and the doc says claude and codex take the desktop credential from `headersFrom`. `claude` still lists `kagent-api-egress` explicitly in `egress:`.
- The roster entries that use manifests from this spec:

| Roster agent | harness | modelConfig | tools | `egress:` extras |
|---|---|---|---|---|
| `claude` (`deploy/roster.yaml:932-`) | `claude` | `claude-ollama` | `github-mcp`, `kagent-api`, `mcp-desktop` | `coding-downloads-egress`, `kagent-api-egress` |
| `codex` (`deploy/roster.yaml:951-`) | `codex` | `codex-ollama` | `github-mcp`, `mcp-desktop` | `coding-downloads-egress` |

  Rendered `egressPolicyRefs` for `claude`: `github-egress`, `coding-downloads-egress`, `kagent-api-egress`. For `codex`: `github-egress`, `coding-downloads-egress`.
- No roster agent lists `kagent-mcp-egress`, `package-registries-egress` or `mcp-desktop-egress`. `package-registries-egress` is reached through the `skills` SandboxTemplate. `kagent-mcp-egress` and `mcp-desktop-egress` are used by pi-go, which is not a roster agent; AGENTS.md §5.0 says they were attached by `kubectl patch` of the live `Agent`, so that wiring is in the cluster only.

### 4.8 Dependency graph

```text
Secret kagent-ollama-cloud (OLLAMA_API_KEY)   [out of band, pre-existing]
  -> ModelConfig codex-ollama  -> Agent codex   (roster)
  -> ModelConfig claude-ollama -> Agent claude  (roster)
       baseUrl -> Service claude-ollama-proxy -> Deployment (nginx) + ConfigMap -> https://ollama.com

EgressPolicy github-egress, linear-egress     [pre-existing, not in deploy/]
EgressPolicy coding-downloads-egress, kagent-api-egress   (egress.yaml)
  -> Agent claude (roster egress:);  coding-downloads-egress -> Agent codex
EgressPolicy coding-downloads-egress, package-registries-egress, github-egress
  -> SandboxTemplate skills (sandbox-skills.yaml)
       needs WorkerPool kagent-default, s3://ate-snapshots/skills, controller sandboxes.guestImage pinned
       created by Agent claude via kagent-api create_sandbox
EgressPolicy kagent-mcp-egress, mcp-desktop-egress    (egress.yaml)
  -> pi-go Agent (patched in cluster, not in repo)
       mcp-desktop-egress needs Secret mcp-desktop-auth (keys authorization and token)
Ingress agent-computer -> Service mcp-desktop   (Service not in repo; see 007)
```

## 5. Failure modes

Each is inferred from the manifests' structure and the comments; none was reproduced for this spec.

| Failure | Where it shows | Cause and fix |
|---|---|---|
| Agent not Ready, or sandbox cannot be prepared, after applying | `kubectl describe agent`, `sandboxtemplate` | A referenced `EgressPolicy` does not exist. Apply `egress.yaml` first, and provide the pre-existing `github-egress` (section 9.1). |
| Sandbox template cannot be prepared with "sandbox workload and guest images must be pinned by sha256 digest" | `SandboxTemplate` status | Controller `sandboxes.guestImage` empty (AGENTS.md line 126). Needs the controller setting, not a change to this file. |
| `pip`, `curl` or `git` fails inside a sandbox with an unresolvable host | sandbox process output | Host not in the template's three policies. DNS answers only for allowed hostnames (ARCHITECTURE §3a). Add the origin to the right policy; origins are whole hosts. |
| `wget` fails TLS inside a sandbox | process output | Needs `--ca-certificate="$SSL_CERT_FILE"` (`docs/TOOLS.md:41`). |
| Claude replies with an authentication error from the model | agent session | `claude-ollama-proxy` down or its `Authorization` rewrite not reached; or Secret `kagent-ollama-cloud` lacks `OLLAMA_API_KEY`. The Service has a readiness probe on `/healthz` only. |
| Claude replies stall after 15 minutes | session | `proxy_read_timeout 900s`. |
| Request larger than 64 MiB rejected | proxy | `client_max_body_size 64m`. |
| `mcp-desktop` returns 401 to pi-go | tool error | `mcp-desktop-auth` missing or its key `authorization` absent while the policy reads that key (section 4.1). |
| `kubectl apply -f deploy/egress.yaml` changes an object edited in the cluster | `kubectl diff` | The file is the source for the five policies. Direct patches of those policies (if any) are overwritten. Run `kubectl diff` first. |
| pi-go loses MCP tools or policies | agent | Re-applying a Harness release manifest can replace them (AGENTS.md §5.0 warning). Not caused by these files. |
| Pod never starts for the proxy | pod events | The image tag `1.29-alpine` is not pulled on an arm64 node. The image is a mutable tag; arm64 availability is not checked here (section 9.8). |

## 6. Security and privacy

- **Egress breadth.** `coding-downloads-egress` allows 44 whole hosts over HTTPS, including `storage.googleapis.com`, `gitlab.com`, `ghcr.io` and `opencode.ai`. Any actor with the policy can fetch or reach any path on them. The file itself says github.com cannot be narrowed to one organisation (AGENTS.md §5.0). Granted to `claude`, `codex` and the `skills` sandbox. The sandbox also gets `github-egress`, which this repo does not define; its breadth is unknown from the repo. `package-registries-egress` allows PyPI and npm, so a sandbox can install arbitrary packages and run them.
- **Cluster-admin tool server.** `kagent-tool-server` runs as ServiceAccount `kagent-tools` bound to cluster-admin and offers `shell`, `k8s_delete_resource`, `k8s_apply_manifest`, `helm_uninstall`, `helm_upgrade` and `cilium_uninstall_cilium`, among others (`docs/TOOLS.md`). Its MCP is unauthenticated. `kagent-mcp-egress` grants it. The only guard is that no roster agent can name it (`knownTool`) and that the policy is attached by hand to pi-go. `kagent-api-egress` exists to avoid this grant.
- **Insecure auth on 8083.** The controller port 8083 serves the `kagent-api` MCP and the whole kagent API with auth mode `insecure`, every caller is `admin@kagent.dev` (AGENTS.md §4, §4.1). `kagent-api-egress` and `kagent-mcp-egress` both open it (`deploy/egress.yaml:107-108` says so). An agent with either can use all kagent tools, including creating sandboxes and invoking other agents' sessions. 8083 must not be exposed beyond the cluster or tailnet. The in-cluster origins use `http`, not TLS.
- **Secrets, out of band, by name only.** Referenced in these files: `kagent-ollama-cloud` (key `OLLAMA_API_KEY`), `mcp-desktop-auth` (key `authorization` in `egress.yaml`, key `token` in the Ingress comment; the Secret holds both), and `anthropic-api-key` (key `ANTHROPIC_API_KEY`, only in a comment, not created). No file contains a secret value. The proxy holds none: the key arrives per request and is not logged. The `mcp-desktop-egress` policy lets the gateway inject the token so it never enters the sandbox. This spec does not state any value.
- **Proxy hardening.** Non-root, RuntimeDefault seccomp, no service account token, all capabilities dropped, no privilege escalation, memory limit 64 Mi. No NetworkPolicy exists in these files restricting who can reach the proxy Service; any pod in the cluster can use it as a header-rewriting relay to `ollama.com` (it sends whatever `x-api-key` the caller supplies).
- **Ingress.** `agent-computer` is tailnet-only; the token is still required on every route except `/healthz` (`deploy/agent-computer-ingress.yaml:6-7`). See 007.
- **Personal data.** None of these files contains backup or transcript content. This spec was written without opening `backup/`.

## 7. Test plan

What exists (all recorded elsewhere, none re-run for this spec):

| Object | Verification on record |
|---|---|
| All files | `kubectl apply --dry-run=server -f <file>` is the documented gate (AGENTS.md §7, header comments). No evidence in the repo that it is run in CI; there is no CI. |
| `modelconfigs.yaml`, `claude-ollama-proxy.yaml` | Header behaviour verified 2026-11-14: `ollama.com` rejects `x-api-key`; `POST https://ollama.com/v1/responses` with Bearer works (comments in both files). Smoke tests: `claude` ran shell commands and answered in Ukrainian; `codex` ran shell commands (AGENTS.md §5.0). |
| `egress.yaml`, `sandbox-skills.yaml` | Claude sandbox flow: create, run, `pip install`, fetch from `dl.k8s.io`, `get.helm.sh`, PyPI, delete, about 18 s (AGENTS.md §5.0, ARCHITECTURE §3a). |
| `kagent-mcp-egress` | pi-go listed `ate-system` pods and sandboxes (AGENTS.md §5.0, ARCHITECTURE §3a). |
| `mcp-desktop-egress` | pi-go, claude and codex listed windows and navigated Chromium (AGENTS.md §5.0). |
| `agent-computer-ingress.yaml` | Verified from the Mac: healthz 204, viewer 200, `/mcp` 401 without token and 200 with it, WebSocket 101 (AGENTS.md §5.0). |
| `docs/TOOLS.md` | Generated from live `status.discoveredTools` on 2026-11-14. |

Gaps:

- No automated test covers these files. There is no YAML lint, schema check or `kubectl --dry-run=client` in the Makefile.
- The nginx config has no `nginx -t` check outside the running pod.
- `internal/roster` tests check `egressPolicyRefs` rendering with the `github-mcp` mapping and the extras order (001 §7), but nothing checks that a policy name used in `roster.yaml` exists in `deploy/egress.yaml` or the cluster.
- `docs/TOOLS.md` is regenerated by hand; tool counts drift on a kagent upgrade.
- A fresh-cluster apply from the repo alone was never done, so the ordering in section 3 is derived, not exercised.

How to prove it works on the cluster (read-only, per AGENTS.md §7): `kubectl get egresspolicy,modelconfig,sandboxtemplate,deploy,svc,ingress -n kagent -l app.kubernetes.io/part-of=pi-bot`; `kubectl diff -f deploy/<file>` returns no diff; `kubectl get agent claude codex -n kagent` shows Ready; `kubectl -n kagent port-forward svc/claude-ollama-proxy 8080` then `curl localhost:8080/healthz` returns `ok`; `bin/pibot-probe -ask claude` and `-ask codex` answer.

## 8. Rollout and rollback

Rollout on the live, shared cluster (AGENTS.md §7): server dry run, then `kubectl diff`, then show the diff to the user and get an OK unless already given, then apply one file at a time in the order of section 3. Do not upgrade kagent, Substrate or the node as a side effect (AGENTS.md §4).

Rollback, per file (no automation exists; none of these has been exercised):

| File | Rollback |
|---|---|
| `egress.yaml` | `kubectl diff` to see the change; revert the file in git and re-apply. Deleting a policy that an Agent or SandboxTemplate still references breaks that object, so remove the reference first. |
| `sandbox-skills.yaml` | Delete SandboxTemplate `skills` (existing sandboxes from it are separate objects; delete them with `delete_sandbox` first). |
| `modelconfigs.yaml` | Delete the two ModelConfigs only after `claude` and `codex` stop referencing them (change `modelConfig:` in the roster and run `pibot-sync -apply`). |
| `claude-ollama-proxy.yaml` | `kubectl delete -f deploy/claude-ollama-proxy.yaml`. The `claude-ollama` ModelConfig then points to a dead URL, so switch it first to the Anthropic variant in section 4.3. |
| `agent-computer-ingress.yaml` | Delete the Ingress; the tailnet name goes away. |

`pibot-sync` never prunes, so rolling back the roster side means editing the cluster by hand. Only objects with `app.kubernetes.io/part-of: pi-bot` are safe to delete; never delete `github-egress`, `linear-egress`, `default-model-config`, `kagent-ollama-cloud` or any object this repo did not create (AGENTS.md §4).

## 9. Open questions

Each item is a disagreement or gap with file and line.

1. **`github-egress` and `linear-egress` are not in `deploy/egress.yaml`.** Re-checked: the file defines five policies, none of them these. `internal/roster/roster.go:68` maps `github-mcp` and `linear-mcp` to them, so every roster agent with those tools renders refs to objects this repo cannot recreate. Also `deploy/sandbox-skills.yaml:32` references `github-egress`. Confirms `specs/001-roster-sync/design.md:353`. Should they move into `deploy/egress.yaml` (their definitions need the GitHub Copilot token handling; not visible in the repo)?
2. **Origin count.** `AGENTS.md:190` says `coding-downloads-egress` has 43 origins. `deploy/egress.yaml:19-71` has 44 `origin:` lines.
3. **Stale policy description.** `AGENTS.md:179` and `docs/ARCHITECTURE.md:224-225` describe `coding-downloads-egress` as `dl.k8s.io` and `release-assets.githubusercontent.com` only; the file holds 44 origins (`deploy/egress.yaml:19-71`).
4. **Policy list incomplete in docs.** `AGENTS.md:72` lists four policies in `egress.yaml` and omits `mcp-desktop-egress` (`deploy/egress.yaml:127`). `docs/ARCHITECTURE.md:223-226` "Grants in use" omits `kagent-api-egress`, `package-registries-egress` and `mcp-desktop-egress`.
5. **Contradiction on `mcp-desktop` use.** `docs/TOOLS.md:254-255` says claude, codex and pi-go use it, and `deploy/roster.yaml:942,961` give it to claude and codex; `docs/TOOLS.md:262` says "no agent uses it yet". Also `docs/TOOLS.md:259-262` lists `mcp-desktop` twice in one paragraph.
6. **Secret key names for `mcp-desktop-auth` (resolved).** `deploy/egress.yaml:138` reads key `authorization`; `deploy/agent-computer-ingress.yaml:7` and `AGENTS.md:201` (`.data.token`) use key `token`. Not a conflict: the Secret was created on 2026-11-14 with both keys (`token` raw, `authorization` as `Bearer <token>`), per the orchestrator's record. The Secret itself is not in the repo and was not re-checked, so a rebuild must recreate both keys. Kept here so the recreation requirement is visible.
7. **`pi-go` wiring is not in the repo.** `kagent-mcp-egress` and `mcp-desktop-egress` are attached to `pi-go` by `kubectl patch` (AGENTS.md §5.0), and `pi-go` is not a roster agent. A rebuild from the repo does not restore it. Should pi-go be adopted in the roster with `egress:`?
8. **Proxy image is a tag.** `deploy/claude-ollama-proxy.yaml:75` uses `nginxinc/nginx-unprivileged:1.29-alpine`, while `deploy/sandbox-skills.yaml:20` pins a digest. arm64 availability of the tag is not recorded (the node is arm64, AGENTS.md §4).
9. **Missing apply header in the Ingress file.** `deploy/agent-computer-ingress.yaml:1-7` has no dry-run/apply comment, unlike the other four files.
