# 106 knowledge-mcp: durable files, memory and search for every agent

Status: Approved (alpha1 scope, user 2026-11-15); alpha1 deployed on k3s 2026-11-15
Updated: 2026-11-15
Covers:
- `mcp-servers/knowledge-mcp/` (Go module: `cmd/knowledge-mcp`, `internal/vault`, `internal/okf`, `internal/index`, `internal/embed`, `internal/mcpserver`, `internal/actorauth`, copied `internal/qmd/...`; `internal/backup` planned)
- `deploy/knowledge-mcp.yaml` (PVC, Deployment, Service, Tailscale egress Service, RemoteMCPServer, EgressPolicy)
- `deploy/roster.yaml` (`tools: [..., knowledge]` on agents that opt in; not yet)
- docs/ARCHITECTURE.md §3c

User decisions (2026-11-15): caller identity through `actorJwt`; backup is a daily, ongoing job that can land as a Git PR; embeddings from Ollama `embeddinggemma-2`, exposed by this same server (`embed`, `rank`); the vault is an [Open Knowledge Format](https://github.com/GoogleCloudPlatform/open-knowledge-format) v0.2 bundle (user pointed at `GoogleCloudPlatform/knowledge-catalog`, whose `okf/` is a frozen copy of that repo).

Brief and options: [brief.md](brief.md). Rules for this folder: [mcp-servers/AGENTS.md](../../mcp-servers/AGENTS.md).

## Alpha1 scope (user, 2026-11-15: "do alpha1 version with current assumptions, we can add more or change")

Alpha1 is built on this design as it stands, with open questions left open. It is a first cut to try on the cluster, so later alphas may change tools and formats.

- **In:** the vault and OKF rules, all tools in "MCP tools" except `backup_status`, the QMD index with keyword + graph + vector search, the embeddings client and `embed` / `rank`, actor JWT identity, `deploy/knowledge-mcp.yaml`, the image.
- **Out, for a later alpha:**
  - **Backup.** No repo has been named, so `internal/backup` isn't built; the PVC is the only copy. The Deployment has no GitHub Secret.
  - **Generated `index.md` files.** `list_files` serves the same purpose. Writes to `index.md` are still refused, so adding generation later doesn't clash with agent files.
  - **The 30-day `.trash/` purge.** Deleted files stay until someone removes them.
- **Nothing is applied to the cluster** without the `kubectl diff` and the user's OK (§7). The roster isn't changed in alpha1: agents opt in later.

### Alpha1 as built (2026-11-15), where it differs from the sections below

- **Page-level vectors.** One vector per concept from QMD's `compile.EmbedInput` (title, summary, the first 2,000 characters), not chunks of at most 2,048 tokens. Chunking (QMD `prefix` units) comes later; it changes vector ids, so it's a full re-embed.
- **Embeddings key header** is `Authorization: Bearer`, agentgateway's default for `apiKey`, not `x-api-key`. The URL is `https://agentgateway.kagent.svc.cluster.local:4000/v1`.
- **`actorJwt`** on RemoteMCPServer `knowledge` is `audiences: [knowledge-mcp]`, `expirationSeconds: 600`. kagent main's translator (`go/core/internal/translator/credentials.go`) binds it as `Authorization: Bearer` on that origin, rejects `kagent-runtime` as an audience and requires 300 to 3600 s; the cluster build's behaviour is checked in the smoke test.
- **One more tool, `status`:** the caller's slug, the index size and the embeddings state, to check identity during rollout.
- **OKF code** lives in its own package, `internal/okf` (frontmatter, provenance stamp, trust tier, lifecycle, `log.md`, §11 validator), used by `internal/vault`.
- **No key Secret, no embeddings.** If `knowledge-mcp-agentgateway` is missing, the pod starts with embeddings off and logs it.
- **`-auth=none -dev-agent`** exists for local runs (the go-sdk middleware still wants some Bearer token).
- **Model tag `latest`, not `270m`.** The Mac Studio already had `embeddinggemma-2:latest` (the 740m build, text + image) and has RAM to spare, so alpha1 uses it; `270m` remains an option (a change re-embeds everything).
- **kagent's `GetSession` reply** on the k3s controller has `Session.agent = AgentProvenance { ResourceReference ref = 1; string uid = 2; }`, one level deeper than the alpha17 tag. The first live call decoded the old shape and was refused (no garbled slug got through); the decoder now reads `AgentProvenance` and rejects anything that isn't a DNS name.

### Deployed (2026-11-15)

- Applied `deploy/knowledge-mcp.yaml` on k3s (image `localhost:5001/pi-bot/knowledge-mcp@sha256:…`, digest in the manifest). The Tailscale operator created egress proxy `tailscale/ts-agentgateway-*`; a test pod reached `mac-studio.example.ts.net:4000` through it with a valid certificate (HTTP 401, no key yet).
- **pi-go is the first consumer (user's request):** AgentTemplate `pi-go` got the tool `knowledge` and Agent `pi-go` got `knowledge-mcp-egress`, by `kubectl patch` like `mcp-desktop` (backups on k3s: `/tmp/pi-go-{template,agent}.before-knowledge.yaml`). A redeploy of pi-go from a release manifest drops both.
- **Smoke test, passed:** from pi-go (BYO harness) `status` returned `agent: pi-go`, so Substrate injects the actor JWT for BYO harnesses too and the claims → session → agent path works; `write_file smoke/alpha1.md` then `search alpha1` found it; a new session read it back; `write_file @chief-of-staff/…` was refused; after a pod restart the index rebuilt from the PVC (`documents: 1`, OKF check 0 problems).
- **Embeddings are off** until Secret `knowledge-mcp-agentgateway` exists. Adding the key to the Mac Studio's agentgateway config is the user's step (README, "Turning embeddings on").

## Context and problem

Scheduled runs are fresh Sessions, so `/data` doesn't carry over between runs (root AGENTS.md §4). Agent output and learned facts are lost or stuck in sessions that expire after 7 days. Agents also can't search what other agents produced. See brief.md for the options. This spec takes option D: a Markdown vault on a PVC, indexed into a QMD knowledge package and served over MCP.

## Goals and non-goals

Goals (v1, phase 1):
- Durable per-agent files: write, append, read, list and delete, surviving runs, sessions and pod restarts.
- One shared `wiki/` that every agent reads and writes, with wikilinks.
- Search over everything: keyword (FTS5), plus vector when an embedding endpoint is configured, plus graph neighbours.
- `remember` / recall of short memory notes per agent.
- Pure Go, `CGO_ENABLED=0`, one static arm64 image.

Non-goals (v1): ingest (YouTube, RSS, web, PDF), git repo indexing, wiki pipelines, ontology extraction, a PiBot UI. They are phases 2 to 4 below, each with its own spec.

## User-visible behaviour

- In `roster.yaml`, an agent gets `knowledge` in `tools:`. `pibot-sync` attaches the MCP server and egress like any other tool.
- Prompts change from "write `/data/chief-of-staff/open-items.md`" to "use the knowledge tools: `write_file open-items.md`". The root AGENTS.md §5.3 table gets a new row: `/data/<agent>/...` → `knowledge` `write_file`/`read_file`.
- An agent sees paths relative to its own space (`open-items.md`). It can read other spaces with a prefix (`@cfo/report.md`, `wiki/kagent.md`).

### Vault layout (on the PVC)

```text
/vault/
  agents/<slug>/          # private to the agent for writes; any agent can read
    memory/               # remember() notes: <yyyy-mm-dd>-<hash8>.md
    ...                   # any files the agent writes
  wiki/                   # shared, writable by every agent; links between pages (see "File format")
  raw/                    # ground truth from ingest (phase 2); read-only for agents
  index.md                # OKF bundle root: frontmatter okf_version: "0.2" only, body generated
  .trash/<date>/...       # deleted files, kept 30 days
  .audit/ops.log          # append-only: time, agent, op, path, bytes (not an OKF file)
  .index/knowledge.db     # QMD knowledge package (SQLite), rebuildable from the files
```

The files are the source of truth. `knowledge.db` can always be deleted and rebuilt (the OKF / QMD principle).

### File format: OKF v0.2

`/vault` is one [OKF](https://github.com/GoogleCloudPlatform/open-knowledge-format) v0.2 bundle (SPEC.md at commit `ad30107`, 2026-08-21, Apache-2.0, станом на 11/2026; the `okf/` folder in `GoogleCloudPlatform/knowledge-catalog` is a frozen older copy, not used). We adopt the format only. The OKF reference agent and viewer are Python and need BigQuery and Gemini, so they're out (AGENTS.md §3). The Go reading and writing code starts from ai-ae-course `labs9/internal/okf` (it already writes `generated.at` and reads v0.1 `timestamp`), using `gopkg.in/yaml.v3` instead of its hand-written frontmatter parser, so unknown keys round-trip.

What it means for the server:
- **Every `.md` file is a concept** with a non-empty `type` (OKF §4.1, §11). If `write_file` gets Markdown without frontmatter, or without `type`, the server adds it from the folder: `Note` (`agents/<slug>/`), `Memory` (`memory/`), `Wiki Page` (`wiki/`), `Source` (`raw/`). A frontmatter block that doesn't parse is rejected, naming the line. Other text files (`.txt .json .yaml .csv`) are stored as they are; OKF says nothing about them.
- **Provenance is stamped by the server, not trusted from the agent.** On every write it sets `generated: {by: kagent/<slug>, at: <UTC now>}` (OKF §5.2, §7 actor `<producer>/<version>`; the version part is the agent slug, since kagent has no agent version). Files the user edits by hand in the backup repo keep `human:<id>`. The backup job is `process:knowledge-backup`. An agent can write `sources`, `status`, `stale_after`, `tags`, `title`, `description` and its own extra keys; it can't set `generated` or `verified` to another actor.
- **`verified`** (trust tiers, OKF §5.3) is added only by people (in the backup repo) or by a later review step (open question 5). Agents see the tier in `search` hits.
- **Links.** OKF links are standard Markdown links, bundle-absolute (`[kagent](/wiki/kagent.md)`) recommended. Prompts tell agents to use that form. The indexer also reads `[[wikilinks]]` (wiki-tools' QMD profile), so pages from wiki-tools still link, but OKF consumers only see Markdown links. Broken links are fine (OKF §6.1).
- **Reserved names** (OKF §3.1): `index.md` and `log.md` aren't concepts. The server generates `index.md` per directory on reindex (OKF §8, title + `description` per entry), and `write_file` refuses to write one. `log.md` may be written by agents but must follow OKF §9 (date headings `## YYYY-MM-DD`, newest first); `append_file` on a `log.md` inserts under today's heading instead of appending at the end. The per-call audit trail moves to `.audit/ops.log`, because OKF's `log.md` is newest-first prose.
- **Lifecycle in search.** `search` drops `status: deprecated` and concepts past `stale_after` unless asked (`include_stale?`), and every hit carries `type`, `status`, trust tier and `generated`. Digest agents (news-bot, producthunt) set `stale_after`, so old digests stop crowding results.
- **Conformance check.** `internal/vault` has an OKF v0.2 validator (§11 rules 1 to 3). The startup walk and the backup job both run it; failures are logged and listed in the backup PR, never silently fixed.
- **The backup repo is the OKF bundle** in git, the distribution OKF recommends (§3), so it opens in Obsidian or any OKF consumer as it is.

### MCP tools

| Tool | Args | Behaviour |
|---|---|---|
| `write_file` | `path`, `content` | Create or replace a file in your own space or under `wiki/`. Text only (`.md .txt .json .yaml .csv`), ≤ 1 MiB. Atomic (temp file + rename). |
| `append_file` | `path`, `content` | Append, creating the file if needed. For logs and running lists. |
| `read_file` | `path`, `offset?`, `limit?` | Read from any space. Line-ranged for large files. |
| `list_files` | `prefix?`, `recursive?` | Path, size and modified time. Default prefix is your space. |
| `delete_file` | `path` | Moves the file to `.trash/`. Own space and `wiki/` only. |
| `search` | `query`, `scope?` (`mine` \| `wiki` \| `all` \| `memory`), `limit?` (10), `type?`, `include_stale?` (false) | Ranked hits: path, title, heading, snippet, score, mode used, plus OKF `type`, `status`, trust tier and `generated`. Deprecated and stale concepts are left out unless `include_stale`. |
| `related` | `path`, `limit?` | Wikilink graph neighbours and backlinks, plus vector neighbours when available. |
| `remember` | `text`, `tags?` | Saves a memory note in `agents/<slug>/memory/` as an OKF concept (`type: Memory`, `tags`, `generated`). Returns its path. |
| `embed` | `texts` (≤ 64, each ≤ 8 KiB), `dimensions?` (768 \| 512 \| 256 \| 128) | Vectors from the same Ollama model the index uses (`embeddinggemma-2:latest`), normalized. Stores nothing. For agents that dedupe or cluster without saving (news-bot, x-research, producthunt). |
| `rank` | `query`, `candidates` (≤ 200 texts), `limit?` (10) | Cosine similarity of `query` against each candidate, sorted, with index and score. Stores nothing. One candidate gives a plain similarity. |
| `status` | (none) | The caller's slug and space, the number of indexed documents and the embeddings state (`on`, `off`, `down: <reason>`). Added in alpha1. |

Every reply is JSON plus a short text summary. Errors name the rule that was broken ("path escapes your space", "raw/ is read-only").

## Design

### Components

```text
kagent agent ──MCP (Streamable HTTP, /mcp, actor JWT)──▶ knowledge-mcp (Deployment, 1 replica)
                                                       ├─ internal/mcpserver  go-sdk server, tools above
                                                       ├─ internal/vault      path rules, atomic writes, trash, .audit/ops.log, OKF frontmatter + validator, lock
                                                       ├─ internal/actorauth  verify actor JWT → session → agent slug (cached)
                                                       ├─ internal/backup     daily snapshot → GitHub branch + PR (stdlib REST)
                                                       ├─ internal/index      debounced reindex → QMD store; search/related
                                                       └─ internal/qmd/...    copied from wiki-tools (store, compile, source,
                                                                              profile, retrieve, graph), qmdvec, chunk, frontmatter
                                                       PVC knowledge-data → /vault
```

- **Identity (`actorJwt`, user's choice).** The `RemoteMCPServer` sets `spec.actorJwt`, so Substrate injects `Authorization: Bearer <actor JWT>` on every call from the executing Actor. `internal/actorauth` verifies the token's signature, expiry and audience, then derives the caller:
  - **What the token holds (from kagent alpha17 source `go/core/internal/substrate/actor_jwt.go` and the live cluster, 2026-11-15):** issuer `https://idp.ate-system.svc` (kagent ConfigMap `actorJwtIssuer`), keys from its OIDC discovery `/.well-known/openid-configuration` → `jwks_uri`, served with a certificate from the `servicedns.podcert.ate.dev/identity` ClusterTrustBundle (the controller mounts it at `/run/substrate-servicedns/trust-bundle.pem`; our pod mounts the same projected volume). Algorithms ES256/RS256/RS384/RS512, `kid` required. Claim `actor.ate.dev: {atespace, actorName, actorUID}`, `sub` = `actor/<atespace>/<actorName>`, `exp`, `nbf`, `iat` required. The audience is whatever the `RemoteMCPServer`'s `actorJwt.audiences` lists (a required field); we use `knowledge-mcp`.
  - **The claims don't name the agent**, only the actor. kagent names actors `session-<lowercase session uuid>` (`substrate.ActorName`), so the server strips the prefix and calls `kagent.api.v1.SessionService/GetSession` on the controller (`http://kagent-controller.kagent:8083`, gRPC-Web, insecure auth inside the cluster as everywhere in §4). `Session.agent` (`AgentProvenance.ref`, a `ResourceReference{namespace, name}`) is the caller. The answer is cached per actor UID for 24 h. Only agents in namespace `kagent` are accepted.
  - The two protobuf messages are encoded by hand with `google.golang.org/protobuf/encoding/protowire` (about 60 lines), so the module doesn't depend on the kagent Go module.
  - Writes are scoped to that agent's slug. A call without a valid token gets 401. An agent can't claim another agent's space.
  - **Seen live (2026-11-15):** real tokens from pi-go sessions (BYO harness) verify and resolve to `pi-go`. **Fallback**, only if that fails: per-agent URLs `/mcp/a/<slug>` with a shared Bearer token. That needs a new user OK, because it changes roster semantics.
  - **Local runs:** `-auth=none -dev-agent <slug>` skips verification for tests and `go run`. The Deployment never sets it, and the server logs a warning at startup when it's on.
- **Path rules** (`internal/vault`, after `vaultguard`): clean the path, reject `..`, absolute paths, symlinks and hidden segments. Writes are allowed only under `agents/<caller>/` or `wiki/`. `raw/` and `.index/` are read-only for tools.
- **Indexing.** A write marks the file dirty. The indexer batches dirty files every 2 s: it re-reads them (`qmd/source.Read`), re-runs `compile` and writes through `store.WriteCorpus`, re-embedding only changed nodes (`ContentHash`). `search` waits up to 3 s for pending writes from the same caller, so an agent can read its own writes. At startup the server does a full walk and compares `DocumentHashes` with the files. That also rebuilds a deleted `knowledge.db`.
- **One package, one process.** `qmd/store` binds sqlite-vec to only one package per process (`vecOwner`), so there's one `knowledge.db` and scopes are path prefixes in queries. A single replica means a single SQLite writer.
- **Embeddings go through the remote agentgateway on the Mac Studio to Ollama (user's choice).** See "Embeddings path" below. If the endpoint isn't set or is down, `search` runs keyword + graph only and says so in `mode`.
- **QMD profile.** A fixed profile for this vault: OKF frontmatter (`type`, `title`, `description`, `tags`, `status`, `stale_after`, `generated`, `verified`) plus wiki-tools' `aliases`; Markdown links and `[[wikilinks]]` as edges; node type from the OKF `type`, falling back to the folder (`agent-file`, `memory`, `wiki`, `raw`).

### Embeddings path: knowledge-mcp → Tailscale → agentgateway on the Mac Studio → Ollama

**User's choice (2026-11-15): agentgateway is remote, at `https://mac-studio.example.ts.net:4000`.** It replaces the earlier plan of a local Ollama in the k3s host's agentgateway compose file, so nothing on the k3s host changes and Ollama's RAM isn't taken from the 15 GB board.

Checked on 2026-11-15:
- **Ollama Cloud has no embeddings.** `/api/tags` lists no embedding model, `/v1/embeddings` returns 404, and `/api/embed` returns 401 with the `kagent-ollama-cloud` key. So Ollama has to run on our own machine.
- **The remote gateway answers.** `GET /v1/models` returns 401 "authentication failed" without a key, from both the Mac and the k3s host (tailnet IP `100.64.0.11`), with a valid public TLS certificate (Tailscale's `ts.net` cert). So it's HTTPS, tailnet only, and needs a key.
- **Not checked, inferred:** that the Mac Studio's agentgateway has an `ollama` provider pointing at a local Ollama, routes `POST /v1/embeddings` (agentgateway's `llm/model_router.rs`, `ollama/*` alias strips the prefix), and that Ollama there has `embeddinggemma-2` pulled. Its config isn't in this repo or on k3s. The spike checks it with a real key.
- **Pods have no tailnet route today.** The k3s host reaches the gateway; pods inside kind don't, so they need the bridge below.

The design:

```text
knowledge-mcp pod ──HTTPS POST /v1/embeddings, SNI mac-studio.example.ts.net,
                    model "ollama/embeddinggemma-2:latest", Authorization: Bearer <knowledge-mcp key>──▶
  Service agentgateway.kagent (ExternalName → Tailscale egress proxy pod) ──tailnet──▶
  mac-studio.example.ts.net:4000 (agentgateway) ──▶ Ollama on the Mac Studio
```

1. **Ollama on the Mac Studio**, next to its agentgateway, run and maintained outside this repo by the user.
   - **Model (user's choice, 2026-11-15):** [`embeddinggemma-2`](https://ollama.com/library/embeddinggemma-2), tag `270m` (the text-only 270M model, about 300-380 MB; the `latest`/`740m` tags add vision and audio encoders we don't need, 1.3 GB). The tag is inferred; pin it by digest in the spike. Facts from the library page (станом на 11/2026): 768 native dimensions with Matryoshka truncation to 512, 256 or 128 (re-normalized), "100+ languages" (Ukrainian is not named, so check it in the spike with a few Ukrainian notes), mean pooling. The page gives two context lengths, 8,192 tokens in the model card and 256K on the tags; chunk to at most 2,048 tokens so either is fine. Store the full 768 dimensions in v1; truncating is a later change and, like a model change, a full re-embed. The page names no license or minimum Ollama version, so check both in the spike.
   - **Availability:** the Mac Studio isn't always on like k3s. When it sleeps or is off, embeddings are down, search falls back to keyword + graph, and nodes written meanwhile are embedded on the next index pass after it's back (Failure modes). Index passes retry unembedded nodes at most every 5 minutes, so a sleeping Mac isn't hammered.
2. **Bridge from the cluster: Tailscale egress (user's choice, 2026-11-15).** A Tailscale operator egress `Service agentgateway` in `kagent`: `type: ExternalName`, annotation `tailscale.com/tailnet-fqdn: mac-studio.example.ts.net`, port 4000. The operator (already installed; ProxyGroup `kagent-ingress` exists for ingress) runs a small egress proxy pod that joins the tailnet and forwards TCP to the Mac Studio. TLS runs end to end from knowledge-mcp to agentgateway, so the proxy sees only ciphertext. Costs: one more proxy pod, and the tailnet ACL must let the operator's proxy tag (`tag:k8s`, inferred; check the operator config) reach `mac-studio:4000`. If the ACL needs a change, that's the user's. No egress Service exists in the cluster yet, so this is the first one: the spike creates it and runs `curl /v1/models` from a pod before anything else depends on it.
3. **A key per consumer.** A new entry `knowledge-mcp` in the Mac Studio agentgateway's `apiKey` policy, added by the user there. The key goes into a new Secret `knowledge-mcp-agentgateway` and is mounted into the pod (it's a plain pod, so there's no Substrate injection). This gives agentgateway's usage log and future budgets (TODO "AgentGateway") a per-consumer line from day one.
4. **Client.** `internal/index` gets a small stdlib OpenAI-format embeddings client (`/v1/embeddings`, batched, 30 s timeout). It replaces wiki-tools' Ollama-native `/api/embed` client, which would bypass agentgateway's LLM routing. Flags: `-embed-url https://agentgateway.kagent.svc:4000/v1`, `-embed-tls-server-name mac-studio.example.ts.net` (the cluster Service name isn't on the certificate, so the client dials the Service but verifies and sends SNI for the Mac's name, against the system roots; no `InsecureSkipVerify`), `-embed-model ollama/embeddinggemma-2:latest`, and the key from `-embed-key-file`.
5. **Swapping models later** is an agentgateway config change on the Mac Studio, for example to `mistral/mistral-embed` or `openai/text-embedding-3-small`. But that sends vault content to a model provider. A changed model or dimension triggers a full re-embed (`ContentHash` includes the model).

### kagent objects (`deploy/knowledge-mcp.yaml`, label `part-of: pi-bot`)

- `PersistentVolumeClaim knowledge-data`, 5 Gi, the kind node's default `local-path` storage class.
- `Deployment knowledge-mcp`: 1 replica, strategy `Recreate`, image `localhost:5001/pi-bot/knowledge-mcp@sha256:…` built on k3s, runs as non-root, read-only root filesystem except `/vault`, requests 50m / 64 Mi, limit 512 Mi.
- `Service knowledge-mcp:8080` (ClusterIP).
- One `RemoteMCPServer knowledge`: URL `http://knowledge-mcp.kagent.svc.cluster.local:8080/mcp`, `protocol: STREAMABLE_HTTP`, `actorJwt` set. Roster `tools: [knowledge]` references it like any other shared tool, so `roster.yaml` semantics don't change.
- `EgressPolicy knowledge-mcp-egress`, allowing origin `http://knowledge-mcp.kagent.svc.cluster.local:8080`. Check during the spike that the BYO harness (pi-go) also gets the actor JWT on this path.
- `Service agentgateway` (Tailscale egress): `type: ExternalName`, `externalName: placeholder` (the operator rewrites it), annotation `tailscale.com/tailnet-fqdn: mac-studio.example.ts.net`, port 4000. The operator owns the proxy StatefulSet it creates; deleting this Service removes it. If the egress policy below ends up a NetworkPolicy, it must also allow the pod to reach this Service.
- `Secret knowledge-mcp-agentgateway`, created out of band: the knowledge-mcp key for agentgateway, mounted as `-embed-key-file`.
- `Secret knowledge-mcp-github`, created out of band: a fine-grained GitHub token for the one backup repo only (Contents and Pull requests: read/write).
- `EgressPolicy knowledge-mcp-backup-egress` on the knowledge-mcp pod's own traffic, if it runs as an actor; otherwise a NetworkPolicy allowing only `api.github.com:443`. Settle which during the spike.

### Backup: daily snapshot as a Git PR (user's choice)

- **Target.** A private GitHub repo that holds only the vault (name to confirm, e.g. `dimetron/pi-bot-knowledge`). Its `main` is the restore point.
- **Schedule.** Every day at 03:00 Europe/Prague, in-process (no CronJob). It's ongoing: it runs every day, and a day with no changes opens no PR and only logs "no changes".
- **What one run does.** It uses the GitHub REST Git Data API with stdlib `net/http`: no local clone, no git CLI, no new dependency.
  1. Diff the vault against the manifest of the last snapshot (`.index/backup.json`: path → blob sha). The manifest is kept only after the PR merges.
  2. Create blobs for the changed files, then a tree on top of `main`'s tree (deleted files as `sha: null`), then a commit.
  3. Create branch `snapshot/<yyyy-mm-dd>` and open a PR titled `knowledge snapshot <date>: +A ~M -D files`. The body lists the changed paths grouped by agent, with sizes, never content.
  4. Merge. Default: merge the PR automatically once it's created (squash), so `main` is always at most a day behind. Reviewing PRs is still possible afterwards. See open question 2 for leaving it open for manual review instead.
- **Excluded:** `.index/` (rebuildable) and `.trash/` (it's in git history anyway).
- **Visibility.** A `backup_status` tool returns the last run, its PR URL, its state and the next run. Each run appends to `.audit/ops.log`. A failure is retried hourly until it succeeds.
- **Restore.** If the PVC is empty at startup and `-restore` is set, the server downloads `main` as a tarball (`GET /repos/{repo}/tarball`) into `/vault`, then rebuilds the index.

### Failure modes

| Failure | Effect | Handling |
|---|---|---|
| Pod restart | Tools fail for ~10 s | kagent retries the tool call or the agent reports it; files are on the PVC |
| `knowledge.db` corrupt or schema changed | Search fails | Delete it and restart: a full rebuild from the files |
| Mac Studio asleep or off, agentgateway or Ollama down, Tailscale down, or the model still loading | No vectors for new writes; `embed` and `rank` return an error | `search` falls back to keyword + graph and reports `mode: keyword`; unembedded nodes are retried at most every 5 min |
| PVC lost (node disk) | Up to one day of changes lost | Restore from the backup repo's `main` (see Backup) |
| Backup run fails (GitHub down, token expired) | No PR that day | Retried hourly until it succeeds; `backup_status` and `.audit/ops.log` show the failure; the next success includes every change since the last snapshot |
| Actor JWT can't be verified (keys rotated, clock skew) | Agents get 401 | Re-fetch keys on an unknown `kid`; allow 60 s skew; the error text says "identity" so it's easy to tell apart |
| Agent writes junk to `wiki/` | Other agents read it | `.audit/ops.log` and the OKF `generated.by` stamp record who wrote what; deleted files stay in `.trash/` for 30 days; v1 keeps no file history |

## Security and privacy

- Agents will store personal data in the vault (mail, calendar, finance summaries). It stays in the cluster. The Service is ClusterIP only, with no Ingress and no tailnet exposure in v1.
- There's no shared Bearer token: callers authenticate with the actor JWT. The agentgateway key and the GitHub token live only in their Secrets and are never in git or logs. `.audit/ops.log` records paths and sizes, never content.
- Outbound calls: `api.github.com` for the backup, and the Mac Studio's agentgateway for embeddings. **Vault text now leaves the k3s box** to the user's Mac Studio over the tailnet (WireGuard plus TLS end to end). It isn't sent to a model provider only while that agentgateway's `ollama/*` route points at its local Ollama; the spike records that.
- The Mac Studio agentgateway's access log must not record embedding inputs (on k3s's gateway, `llm.prompt` and `llm.completion` are removed; check the same for `/v1/embeddings` there) before turning it on.
- The egress `Service agentgateway` is reachable by any pod in the cluster, and agentgateway's API keys are what protect it. The endpoint is already reachable by every tailnet device; this adds the cluster's pods to that set.
- **The backup puts personal data on GitHub.** The vault will hold mail, calendar and finance summaries, and the backup copies them into a GitHub repo. Root AGENTS.md §2 keeps `backup/` off remotes for that reason. The user chose a Git PR backup, so the conditions are:
  - The repo is private, with no collaborators.
  - The token is fine-grained and limited to that one repo.
  - PR bodies list paths only, never content.
  - Agents can be told to keep raw personal data out of the vault (prompt rule).
  - The user confirms the repo name and that this trade-off is OK (open question 2).
- The actor JWT is verified on every call and never logged.

## Test plan

- Unit (`httptest`, temp dirs, no network):
  - `vault`: path rules table (escape, symlink, hidden, cross-space write denied, raw read-only), atomic write, trash, `.audit/ops.log` format; OKF: `type` defaulted per folder, `generated` stamped and not spoofable, unknown keys round-trip, bad frontmatter rejected, `index.md` write refused, `log.md` append lands under today's heading, §11 validator against the OKF repo's sample bundles (copied as test fixtures).
  - `index`: write → search finds it; edit → old text gone; delete → gone; rebuild from an empty db matches the incremental result; read-your-writes wait.
  - `mcpserver`: an in-process go-sdk client calls each tool with test-signed JWTs for two agents and checks scope enforcement, 401 without a token, and the error texts.
  - `actorauth`: valid, expired, wrong-audience and unknown-`kid` tokens against an `httptest` JWKS; session → agent lookup through a fake kagent API; cache.
  - `backup`: an `httptest` fake of the GitHub Git Data and Pulls APIs checks blobs, tree (including deletes), branch, PR body (paths only), merge, no-change day, retry after failure, manifest update only after merge, and restore from a tarball.
  - Copied QMD packages keep their tests (`qmdtest` fixture).
- Build checks: `CGO_ENABLED=0 go build ./...`, `go vet ./...`, `go test ./...`, and the no-cgo `go list` check from mcp-servers/AGENTS.md.
- Cluster smoke test, with the user's OK:
  1. `chief-of-staff` writes `open-items.md` in run 1.
  2. A second run (`TriggerScheduledRun` or a new session) reads it back.
  3. `cfo` can read it but not write it.
  4. `search` finds it from `claude`.
  5. pi-go (BYO harness) lists files.
  6. Trigger a backup run by hand (`-backup-now`, or the `backup_status` tool with `run: true`); a PR appears in the backup repo and merges; a second run with no changes opens nothing.

  What proves it works: steps 1 and 2 pass across two sessions.

## Rollout and rollback

1. Build the image on k3s (`linux/arm64`, `CGO_ENABLED=0`) and push it to `localhost:5001`.
1a. On the Mac Studio, done by the user (outside this repo): `ollama pull embeddinggemma-2` (already done: `:latest` is on the Mac Studio), an `ollama` route in agentgateway if it's missing, and a `knowledge-mcp` API key. Check with `curl https://mac-studio.example.ts.net:4000/v1/embeddings` and that key from the k3s host. Nothing changes on the k3s host. Check the tailnet ACL for the operator's proxy tag before step 3, which creates the egress Service with `deploy/knowledge-mcp.yaml`.
2. Create the private backup repo and Secret `knowledge-mcp-github` out of band.
3. `kubectl apply --dry-run=server -f deploy/knowledge-mcp.yaml`, then `kubectl diff`, then apply with the user's OK.
4. Opt in `chief-of-staff` only (`tools: [knowledge]`, prompt paths rewritten, marked `reconstructed: true` where its prompt changes). `pibot-sync` dry run, then `-apply`. Smoke test.
5. Fan out to the agents that use `/data` (lesson series, BI, CFO), then the rest.

Rollback: remove `knowledge` from the roster and re-sync; delete the Deployment. The PVC is kept unless the user says otherwise.

## Later phases (separate specs, listed so v1 leaves room)

- **Phase 2, ingest:** `ingest_url` (web via `webpage`/`htmltext`), `ingest_pdf` (pure-Go `pdfmd`), RSS feeds on a schedule (`feed`, `ingest`) into `raw/`. YouTube transcripts need yt-dlp, which can't run in this process (mcp-servers/AGENTS.md §1), so they come through TubeAlfred MCP or a sandbox job that writes to `raw/`.
- **Phase 3, git repos:** clone and index repos with module and import relations (`repoindex`/`repograph`). It depends on canopy and tree-sitter being pure Go, which needs checking. Clones need github egress.
- **Phase 4, wiki pipelines:** scheduled kagent runs (not in-server code) that turn `raw/` into `wiki/` pages, link them and lint them. This reuses the wiki-tools pipeline ideas as agent prompts plus these tools.
- **Library in PiBot:** list and open vault files from the agent panel (a new desktop service call through the same MCP endpoint).

## Open questions

1. **Agent identity. Decided: `actorJwt`.** Kept for the record: the plan was one `RemoteMCPServer` per agent with the slug in the URL (~25 objects, rendered by `pibot-sync`). Alternatives: (a) one shared server and a `space` argument agents fill in themselves, so any agent can write anywhere; (b) use `RemoteMCPServer.spec.actorJwt`. The installed CRD has it (checked 2026-11-15): "authenticates as the executing Actor with Authorization: Bearer. Substrate injects the token." With it, one shared `RemoteMCPServer` would do, and the server verifies the JWT and derives the caller. Still unknown: whether the claims name the agent or only the actor (`kagent/session-<id>`, which would need a session → agent lookup through the kagent API), and where the verification keys come from. Build step 1 checks the claims, the verification keys, and whether pi-go gets the token.
2. **Backup. Decided: daily, as a Git PR.** Still open: (a) the repo name; (b) auto-merge (default) or leave each day's PR open for review, though PRs that stay open let the restore point drift; (c) the user confirms that personal data in a private GitHub repo is OK (see Security and privacy).
3. **Embeddings. Decided (user, 2026-11-15):** Ollama `embeddinggemma-2` (tag `latest`, the one already pulled on the Mac Studio) behind the remote agentgateway at `https://mac-studio.example.ts.net:4000`, reached from pods through a Tailscale egress Service. Still to check in the spike: (a) the operator's proxy tag and the tailnet ACL; (b) that the Mac's agentgateway routes `/v1/embeddings` to a local Ollama and doesn't log inputs; (c) the user creates the `knowledge-mcp` key there.
4. **Size of a full recompile.** `compile.Run` takes the whole corpus (edges need every doc). It's fine for a few thousand files. Measure it on a 5k-file fixture before phase 2 adds `raw/` at volume.
5. **Should `wiki/` writes need review?** For example, agents write to `wiki/_proposed/` and Chief of Staff or the user promotes them. v1: direct writes plus `.audit/ops.log`. OKF trust tiers fit this: agent writes stay unverified until a person or a review step adds `verified`.
6. **A separate embeddings MCP? Decided: no (user, 2026-11-15: "use embeddings from ollama in the same mcp").** knowledge-mcp itself exposes `embed` and `rank` (see MCP tools) over the same agentgateway → Ollama route and client it uses for indexing, so there is one model name, one key and one server. If embeddings are down, both tools return an error naming the cause; they never fall back. Load on the host Ollama is bounded by the per-call limits and the single loaded model.
