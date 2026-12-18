# 111 plan

1. `internal/sessionlog`: `Root`, `New`, `Append`, `Record`, image redaction. Tests. Verify: `go test ./internal/sessionlog`.
2. `internal/desktop`: a `*sessionlog.Log` on `Service`; log in `Send`, `Respond`, `run`, `Stop`. Test with the fake API. Verify: `go test ./internal/desktop`.
3. `cmd/pibot`: create the log from `sessionlog.Root()` at startup. Verify: `make app`, send a message, read `events.jsonl` with `jq`.
4. Docs: AGENTS.md §3 layout and §8, docs/ARCHITECTURE.md, specs/README.md. Verify: `make test`.
