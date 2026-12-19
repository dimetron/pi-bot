# pi-bot

A desktop client for an agent team that runs on [kagent](https://kagent.dev/) and Agent Substrate.
The agents stay in the cluster; pi-bot is the window, tray icon and notifications in front of them.

![pi-bot: agent list, chats, a conversation and the agent panel](docs/screenshoots/pi-bot.png)

- **Chat** with any agent: streamed Markdown replies, tool-call cards, thinking blocks, approvals and questions, Mermaid diagrams.
- **Schedules** per agent: pause, resume, run now, recent runs, and a notification when a run finishes.
- **Agent computer**: watch or drive the shared desktop an agent uses, with a terminal.
- **Dashboards** for Substrate actors and an agent's tools.
- **Profiles** for several kagent servers, each with an optional proxy or SSH tunnel.

It is a [Wails v3](https://v3.wails.io/) app (macOS first, also Windows and Linux) with a hand-written frontend and no npm.
The rest is plain Go: `pibot-sync` applies a roster file as kagent agents and schedules, `pibot-probe` checks connectivity.

## Quick start

```sh
make app && make run          # builds and opens bin/pi-bot.app (macOS)
make test
```

By default the app talks to a kagent API on this machine, `http://kagent-api.localhost:8080`.
For another server add a profile in Settings, or start with `-url <origin>` or `PIBOT_KAGENT_URL`.
The client calls gRPC-Web under `<origin>/api`.

```sh
make build
bin/pibot-probe                                   # read-only connectivity check
bin/pibot-sync -roster examples/roster.yaml       # dry run; add -apply to create the agents
```

## Docs

- [AGENTS.md](AGENTS.md): conventions, layout, and what the app does.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), [docs/DESIGN.md](docs/DESIGN.md), [docs/TOOLS.md](docs/TOOLS.md).
- [specs/](specs/README.md): one folder per feature, written before the code.

Host names and addresses in docs, specs and tests are placeholders (`example.ts.net`, `100.64.0.10`).
