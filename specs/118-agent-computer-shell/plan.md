# 118 plan (phase 1)

Updated: 2026-11-17

| # | Step | Verify | State |
|---|---|---|---|
| 1 | desktop-gw: shell-scoped tickets (`tickets.go`, `ticketHandler`), `GW_SHELL` | `TestShellTicketScope`, `TestShellRefusesScreenTicketsAndOffSwitch` | done |
| 2 | desktop-gw: `/ws/shell` session loop (`shell.go`) with env scrubbing, 4-shell limit, hangup on close | `TestShellSession`, `TestShellHangupOnDisconnectAndLimit` (macOS and Linux) | done |
| 3 | desktop-gw: pure-Go PTY (`pty_linux.go`, `pty_other.go`) | `TestLinuxPTY`, `TestLinuxPTYHangup` in `golang:1.27` linux/arm64 | done |
| 4 | desktop-gw README: endpoint and `GW_SHELL` | read | done |
| 5 | PiBot: `AgentComputerShellTicket` (scope, old-gateway and turned-off errors) | `TestAgentComputerShellTicket` | done |
| 6 | PiBot: vendor ghostty-web 0.4.0 + licence, provenance | `TestVendoredGhosttyWeb`; checksum equals unpkg and pi-go | done |
| 7 | PiBot: `terminal.js`, Screen \| Terminal switch in `screen.js`, card button, `/terminal`, styles | `node --check`; `make test` | done |
| 8 | Docs: AGENTS.md §3 and §8, ARCHITECTURE.md §3b | read | done |
| 9 | `make app` | builds and signs `bin/pi-bot.app` | done (the Terminal view in the app not yet checked by hand) |
| 10 | Build `mcp-desktop` (tag `shell`) on k3s, back up the SandboxTemplate, `kubectl diff`, apply after OK | thin image on the live `cua-signins` (only desktop-gw rebuilt), digest `835f20a3…`; diff shown, user OK, applied; sandbox replaced on request | done |
| 11 | Cluster smoke test (spec §6), AGENTS.md §5.0 image digest | Go WebSocket client through agent-computer-proxy: hello 100x30, `stty size` 30 100 then 43 132 after resize, uid 65532, TERM, /data, 0 `GW_*`, Ctrl-C stops `sleep 30`, exit 5 → `{"t":"exit","code":5}` + normal close. Manual check in the app pending; spec Implemented once merged | partly done |
| 12 | Tools in the image: curl, kubectl, Helm, pi-go (`Dockerfile.overlay`, digest `6ca4724a…`) | versions from a live shell; github.com 200 through the gateway | done |
