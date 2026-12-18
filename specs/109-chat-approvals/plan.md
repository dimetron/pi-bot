# 109 plan

1. `internal/grpcweb`: `WithHeader`, plus a test. Verify: `go test ./internal/grpcweb`.
2. `internal/chat/hitl.go`: `Pause`, `Response`, `parsePause`, `ResponseText`, `Payload`; wire `status()`, `Map`, `History`. Tests. Verify: `go test ./internal/chat`.
3. `internal/kagent`: the extension header on A2A calls, a shared `stream` helper, `Respond`. Tests with a fake gRPC-Web server. Verify: `go test ./internal/kagent`.
4. `internal/desktop`: factor `run` out of `Send`, add `Respond`, extend the API interface, test. Verify: `go test ./internal/desktop`.
5. Frontend: `pauseCard`, `startTurn`, history rendering, composer lock and answer mode, CSS. Verify: `make app` and a manual check.
6. Cluster smoke test: an `ask_user` round trip on `chief-of-staff` through a scratch Go program using `internal/kagent`.
7. Docs: AGENTS.md §8, docs/ARCHITECTURE.md, specs/README.md, the 003/005/006 cross-references.
