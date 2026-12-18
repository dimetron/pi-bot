# 112 plan

Work in `.worktrees/112-admin-dashboards` (branch `feat/112-admin-dashboards`).

## Phase 1 (app-only)

1. ~~Find the invalid-UTF-8 field~~ Done 2026-11-16: version skew (design §4.1). Bump `github.com/kagent-dev/kagent/go` to `4a5c758` and the Substrate `replace` to `v1.0.0-rc2` in every module that pins them; update AGENTS.md §3. Verify: `make test`, `pibot-probe` lists agents, the three Substrate RPCs decode.
2. ~~Check whether `ListSubstrateActors` carries actor status~~ Done 2026-11-16: it does (open question 3).
3. Done. `internal/kagent`: `SubstrateSummary`, `SubstrateActors`, `SubstrateWorkers` with fake-server tests. Verify: `go test ./internal/kagent`.
4. Done. `internal/desktop`: `Substrate()` join + cache, tests. Verify: `go test ./internal/desktop`.
5. Done (coded; badge on a real finished run not yet seen in the app). Alerts: sidebar badge per agent, Alerts section in the Schedules tab, remove the Alerts tab, tray item retargeted. Verify: `make app`, a finished run shows the badge.
6. Done (checked in a browser preview with live-captured data). Dashboards tab shell and `dashboards.js` SVG helpers; Substrate page. Verify: `make app`, actor grid matches `GetSubstrateSummary` counts.
7. Done (live dot checked by hand, not from a real pi-go turn yet). Tools page: ring, icon tiles (add simple-icons SVGs with their licence to `frontend/icons/`), live dots from the chat stream, Team view. Verify: a pi-go turn animates its tools.
8. Done. Docs: AGENTS.md §8, docs/ARCHITECTURE.md, specs/README.md.

## Phase 2 (cluster; each step needs the user's OK after a `kubectl diff`)

9. Inspect atenet-egress metrics and logs for per-host and refusal data; settle open question 2.
10. `internal/observer` + `cmd/pibot-observer` with `httptest` tests; `make nocgo` includes it.
11. `deploy/observer.yaml`; build the arm64 image on k3s; `kubectl auth can-i` checks; apply after OK.
12. Prometheus scrape for atenet-egress (backup ConfigMap first); apply after OK.
13. App: observer URL and token in Settings; Cluster and Egress pages. Verify: `make app`, both pages against the live cluster.
14. Docs, spec status Implemented.
