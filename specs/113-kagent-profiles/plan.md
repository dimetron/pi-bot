# 113 kagent profiles: plan

Updated: 2026-11-16. Each step builds and tests on its own.

1. `internal/settings`: `Profile`, `Proxy`, `NormalizeProxy`, `Redacted`, migration of `kagentUrl` (+ `.pre-113` backup). Tests. ✅
2. `internal/kagent`: `SetEndpoint(url, rt)`; `SetURL` wraps it. ✅
3. `internal/watch`: `Reset`, with a generation counter so a poll still running against the old server keeps nothing. Test. ✅
4. `internal/desktop`: `Transport`, `Profiles`, `SaveProfile`, `RemoveProfile`, `UseProfile`, `TestProfile`. `Status` gains profile, proxy and source. `SaveSettings` and `TestEndpoint` are removed. Tests, including a real HTTP proxy. ✅
5. `cmd/pibot`:
   - `endpoint()` returns a `launch` (profile, proxy).
   - `-proxy` / `PIBOT_KAGENT_PROXY`.
   - The transport goes to the client and to `Dial`.
   - The tray's alerts refresh on `settings`.
   - Test. ✅
6. Frontend: the footer selector (`index.html`, `app.js`, `style.css`) and the Settings Profiles section (`settings.html`, `settings.js`). ✅
7. Docs: AGENTS.md §8, ARCHITECTURE.md, a note in spec 005, README. ✅
8. Manual check in the rebuilt app (`make app`):
   - Switch Default → Tunnel → back.
   - A SOCKS profile through `ssh -D 1080 k3s`.
   - No alert flood after a switch.
   
   ⏳ user
