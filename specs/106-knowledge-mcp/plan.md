# 106 knowledge-mcp: alpha1 plan

Updated: 2026-11-15
Design: [design.md](design.md) (Approved, alpha1 scope). Rules: [mcp-servers/AGENTS.md](../../mcp-servers/AGENTS.md).

Each step ends with `CGO_ENABLED=0 go build ./... && go vet ./... && go test ./...` passing in `mcp-servers/knowledge-mcp`.

1. **Module skeleton.** `go.mod` (`go 1.27.3`), `cmd/knowledge-mcp`, README with the dependency list and provenance table. Verify: builds, the no-cgo `go list` check prints nothing.
2. **Copy QMD from wiki-tools** (`store`, `compile`, `source`, `profile`, `retrieve`, `graph`, `prefix`, `qmdvec`, `frontmatter`, `chunk`) under `internal/qmd/...`, with a provenance header per package. Drop `prefix.OllamaGen` so the `ollama` package isn't needed. Verify: the copied tests pass.
3. **OKF links as edges.** `compile` also reads bundle-absolute and relative Markdown links to `.md` files. Verify: a new test with both link forms.
4. **`internal/vault`.** Path rules, atomic write, append, read with line ranges, list, delete to `.trash/`, `.audit/ops.log`, OKF frontmatter (default `type`, server-stamped `generated`, unknown keys kept, bad YAML rejected), reserved `index.md` / `log.md` rules, the §11 validator. Verify: table tests from the design's test plan.
5. **`internal/embed`.** OpenAI-format `/v1/embeddings` client with key file, TLS server name, batching, timeout; cosine `Rank`. Verify: `httptest` TLS server.
6. **`internal/index`.** Startup walk, dirty set, 2 s batches, read-your-writes wait, search with scope / type / stale filters, related, retry of unembedded nodes every 5 min. Verify: write → search, edit, delete, rebuild equals incremental, keyword fallback when embeddings fail.
7. **`internal/actorauth`.** OIDC discovery + JWKS (stdlib crypto), claim checks, session → agent through gRPC-Web `GetSession` (protowire), cache. Verify: `httptest` issuer and fake controller; valid, expired, wrong audience, unknown `kid`, bad `sub`, foreign namespace.
8. **`internal/mcpserver` + main.** go-sdk Streamable HTTP on `/mcp`, `/healthz`, auth middleware, every alpha1 tool. Verify: in-process client tests for two agents (scope, 401, error texts).
9. **Image and manifests.** `Dockerfile` (scratch + CA roots, arm64, `CGO_ENABLED=0`), `deploy/knowledge-mcp.yaml`. Verify: `kubectl apply --dry-run=server`. Applying waits for the user's OK.
10. **Docs.** Root AGENTS.md §3 dependency decisions and layout, docs/ARCHITECTURE.md component entry, spec drift check.

## Status (2026-11-15)

All ten steps are done.
- `make test` passes: vet, every test, no cgo. `make cover`: 79 to 87 % per package.
- The image is built on k3s and deployed; `kubectl diff` was clean before each apply.
- pi-go has the tool and passed the cluster smoke test (design.md, "Deployed").

Still open:
1. **Embeddings:** the agentgateway key and Secret `knowledge-mcp-agentgateway` (user's step; README, "Turning embeddings on"), then check that `status` reports embeddings `on`.
2. **More agents:** roster `tools: [knowledge]` and `egress: [knowledge-mcp-egress]`, starting with chief-of-staff, and its prompt moves from `/data/...` to the knowledge tools (root AGENTS.md §5.3).
3. **Later alphas:** backup (needs a repo name), chunked vectors, generated `index.md`, the trash purge.
