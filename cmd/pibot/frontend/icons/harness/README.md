# Harness icons

Agent avatars for agents that run on these harnesses. `internal/kagent` picks
one per agent from its Harness (`kagent.HarnessIcon`). They are the products'
own marks, used only to say which runtime an agent uses. The trademarks belong
to their owners.

| File | Harness | Source | License |
|---|---|---|---|
| `adk.svg` | Google ADK (kagent's managed `kagent` runtime) | simple-icons 16.35.0 `google`, brand blue #4285F4 (brand resources: about.google/brand-resource-center) | CC0 1.0 (icon data) |
| `pi.svg` | Pi, pi-go | simple-icons 16.35.0 `pi` (from pi.dev/favicon.svg) | CC0 1.0 (icon data) |
| `claude-code.svg` | Claude Code | simple-icons 16.35.0 `claude`, brand colour #D97757 | CC0 1.0 (icon data) |
| `codex.svg` | Codex | kagent UI `ui/src/components/icons/OpenAI.tsx` (kagent-dev/kagent b51b1d31) | Apache-2.0 |
| `cursor.svg` | Cursor | simple-icons 16.35.0 `cursor` (from cursor.com/brand) | CC0 1.0 (icon data) |
| `opencode.svg` | OpenCode | simple-icons 16.35.0 `opencode` (anomalyco/opencode `packages/identity/mark.svg`) | CC0 1.0 (icon data) |
| `hermes.svg` | Hermes Agent | kagent UI `ui/src/components/hermes-logo.tsx` (from lobehub.com/icons/hermesagent) | Apache-2.0 |
| `openclaw.svg` | OpenClaw | kagent UI `ui/src/components/openclaw-logo.tsx` (from openclaw.ai/favicon.svg) | Apache-2.0 |

simple-icons tarball `simple-icons-16.35.0.tgz`, registry integrity
`sha512-TCfl/2+GTrx0nCo4pEWGvxhOb8c6NsqOU1OpwjtF4lwJAthB8IYVD0fuIMjLMg6JFuG1YBO0t1iETQqJLqkoJA==` (verified).
The single-colour marks are filled black; the UI inverts them in dark mode.
(simple-icons' `hermes` is a parcel company, not Hermes Agent, so it is not used.)
