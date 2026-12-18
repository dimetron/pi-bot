# 113 kagent profiles: brief

Updated: 2026-11-16

## Problem

PiBot talks to one kagent server. Settings has a single endpoint field, and switching means retyping a URL. There are now several servers worth switching between: blue (`kagent.example.ts.net`), green (`kagent-green…`, spec 107), the local OrbStack cluster (`pibot-local`, spec 107 §5.9), and the SSH tunnel to the controller (`http://127.0.0.1:18083`, AGENTS.md §4.1). Some of them can't be reached directly from where the app runs, so a profile also needs a way to go through a proxy (user request, 2026-11-16: "allow access via proxy").

## Goals

- Several saved profiles, each a name, a kagent URL and an optional proxy.
- A selector at the bottom left of the sidebar (the connection footer) that switches the running app in one click.
- Profiles are managed in Settings: add, edit, test, remove.
- Switching leaves nothing from the old server behind: no stale chats, and no alerts flood from the watcher.

## Non-goals

- Several servers at once (merged agent lists, one window per server).
- A token per profile. kagent runs `insecure` auth; `KAGENT_TOKEN` keeps today's scoping (launch host and default only).
- An agent computer or Langfuse per profile. Both stay global in v1 (open question 1).
- Starting SSH tunnels from the app. A tunnel profile is just its URL, with the tunnel started by hand.

## Options considered

1. **A list of named URLs + an active id in `settings.json`** (chosen). This is the smallest change: switching reuses today's `SetURL` + `settings` event path.
2. **One settings file per profile.** That would cover the agent computer and Langfuse too, but it duplicates secrets and makes the migration harder. Rejected for v1.
3. **Proxy from the environment only** (`HTTPS_PROXY`). Go already honours it, but it is global, invisible in the UI and not per server. Kept as the "System" proxy mode.
