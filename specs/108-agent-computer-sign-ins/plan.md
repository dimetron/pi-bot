# 108 plan: agent computer sign-ins

Design: [design.md](design.md) (Approved 2026-11-15). Each step can be checked on its own. Steps 1 to 3 change only the app and touch no cluster. Steps 4 and 5 change images and need the user's OK before they go to k3s.

1. **`internal/browsercookies`** (Mac side, pure Go).
   - What it does: lists Chrome profiles from `Local State`, lists sites with cookie counts (no Keychain needed), copies and reads the `Cookies` DB, decrypts `v10` with the per-host SHA-256 prefix, maps rows to CDP `CookieParam`, groups by site and filters by the ticked sites.
   - Keychain sits behind an interface.
   - Dependency: `modernc.org/sqlite v1.60.1` (pure Go, the version wiki-tools uses), recorded in root AGENTS.md §3. PBKDF2 comes from stdlib `crypto/pbkdf2`.
   - Check: `go test ./internal/browsercookies` with a fixture DB built in the test (meta version 23 and 24, expired, session, unknown prefix, partitioned, bad checksum).
2. **`internal/settings` + `internal/desktop/signins.go`.**
   - Settings: `SignInProfile` and `SignInSites` (names only), plus `SignInAutoSync`.
   - Bound calls: `SignInProfiles()`, `SignInSites(profile)`, `SaveSignIns(profile, sites, autoSync)`, `SyncSignIns()`, `RemoveSignIns()`, `AgentComputerSignIns()`.
   - Cookies are posted from Go; the frontend sees counts only.
   - Check: `httptest` fake desktop-gw. Assert the token header and payload, that no value appears in any JSON the frontend receives, and the 404 message from an old gateway.
3. **Frontend.** The Settings "Sign-ins" section (profile, searchable site list with counts, Sync now, Remove, auto-sync switch, warning) and the "Signed in: …" line on the agent computer card with ↻. Check: `node --check`, then a manual run of the app.
4. **desktop-gw `cookies.go`** (`tmp/mcp-desktop-demo`).
   - Endpoints, behind the token: `POST /cookies`, `GET /cookies/domains`, `DELETE /cookies`. They work over loopback CDP (`/json/version` → browser websocket → `Storage.setCookies` / `getCookies`, `Network.deleteCookies`), with size limits and logs that hold counts only.
   - Check: unit tests with a fake CDP websocket.
   - Image build on k3s and the SandboxTemplate patch by digest: **user OK**.
5. **agent-computer-proxy handoff.** Before it replaces a sandbox at TTL, it exports cookies from the old desktop-gw over its tunnel (a separate internal token, a route not on the Ingress) and sets them in the new one, holding them in memory only. Check: a unit test with two fake gateways. Then a manual forced replacement. Deployment patch: **user OK**.
6. **Docs.** Root AGENTS.md §8 (agent computer bullets) and §3 (dependency), docs/ARCHITECTURE.md §3b, spec 007/101 cross-links, `specs/README.md`, `Implemented` once merged. Run `egm-drift-report specs/108-agent-computer-sign-ins`.
