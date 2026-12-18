# 106 knowledge-mcp: brief

Updated: 2026-11-15

## Problem

Agents in kagent have nowhere durable to keep what they produce or learn:

- Each scheduled run is a fresh Session with its own Actor. A file written to `/data` in one run is most likely gone in the next (root AGENTS.md §4, open issue). Chief of Staff's `open-items.md`, the lesson-series `INDEX.md` files and BI's `W<week>_IDEAS.md` all depend on it.
- Agent output (digests, research, drafts) lives only in chat sessions, which idle-expire after 7 days.
- There's no shared, searchable knowledge that agents can read across runs or from each other: no notes, sources or wiki pages.

TODO.md, "Agent Knowledge MCP", asks for a permanent store of artifacts, memory and knowledge, then a Go wiki MCP with ingest (YouTube, RSS, web, PDF), git repo indexing and wiki pipelines.

## Goals

1. Agents can write, read, list and delete files that survive across runs and sessions (the `/data` replacement).
2. Agents can search everything stored: keyword search first, vectors when embeddings are available, and wikilink graph neighbours.
3. Each agent has its own space, plus a shared wiki every agent can read.
4. It's one MCP server, attached like any other tool (`RemoteMCPServer` + `EgressPolicy`, roster `tools:`).
5. Pure Go, no cgo (mcp-servers/AGENTS.md).

## Non-goals (v1)

- Ingest from YouTube, RSS, web or PDF (phase 2), git repo indexing (phase 3) and wiki pipelines (phase 4). Interfaces stay open for them.
- Ontology/O-RAG extraction and RDF.
- A UI. The PiBot Library tab can read from it later, in a separate spec.
- Replacing kagent's `Harness.spec.kagent.memory`. It's per-harness and needs pgvector. We don't use it.

## Options considered

| Option | For | Against |
|---|---|---|
| A. kagent long-term memory (`Harness.spec.kagent.memory`) | Built in | Only the `kagent` harness; needs pgvector and an embedding ModelConfig; opaque memories, not files; claude, codex and pi-go don't get it |
| B. Git-backed store through the existing `github-mcp` | Versioned and off-cluster | Every write is a commit/PR round trip; no search; agents need repo write tokens |
| C. One long-lived session per agent | No new component | Fights kagent's model (each run is fresh); sessions expire; no search |
| **D. knowledge-mcp: a Markdown vault on a PVC + a QMD knowledge package (SQLite FTS5 + sqlite-vec + graph)** | Works for every harness through MCP; files stay plain Markdown; search and graph from code we already have | A new server to run and back up |

**Recommendation: D.** It reuses ai-ae-course `wiki-tools` almost as-is: QMD store, compile, retrieve and graph, `qmdvec`, `chunk` and `frontmatter`, plus the `taskmcp` server shape. Phase 2 reuses `pdfmd`, `feed`, `htmltext`, `webpage` and `ingest`. The labs' `okf` package (week5 Day9) gives the trust boundary we keep: `raw/` is ground truth and the agent only reads it, `wiki/` is where it writes, `index.md` is deterministic and `log.md` is append-only.

## Reuse inventory (ai-ae-course @ `aca3e0c8`, wiki-tools)

| Package | Lines | Use | Phase |
|---|---|---|---|
| `qmd/store`, `qmd/compile`, `qmd/source`, `qmd/profile` | ~3000 | Knowledge package (SQLite schema, FTS5, nodes, edges, wikilinks, incremental by content hash) | 1 |
| `qmd/retrieve`, `qmd/graph` | ~1300 | Keyword + vector fusion, graph expansion and ranking | 1 |
| `qmdvec` | 562 | sqlite-vec on modernc (pure Go) | 1 |
| `ollama` (Embed only) | small | `/api/embed` for vectors | 1 (optional) |
| `chunk`, `frontmatter` | ~780 | Heading-based chunks, YAML frontmatter | 1 |
| `taskmcp` (pattern) | 593 | go-sdk MCP server shape, narrow tools, no caller-chosen paths | 1 |
| `vaultguard`, `vaultlock` (ideas) | ~1500 | Write-path allow-list, cross-process lock | 1 (simplified) |
| `pdfmd`, `feed`, `htmltext`, `webpage`, `ingest`, `rawpage` | ~7000 | PDF/RSS/web ingest into `raw/` | 2 |
| `repoindex`, `repograph` | ~1400 | Git repo structure graph (canopy, check it's pure Go) | 3 |

None of the phase-1 packages has `import "C"`. modernc SQLite and viant sqlite-vec are pure Go.
