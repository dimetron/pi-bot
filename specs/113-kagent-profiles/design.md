# 113 kagent profiles: several servers, a selector in the sidebar footer, optional proxy

Status: Implemented (approved by the user 2026-11-16, as written; CLI proxy override: yes). Manual check in the rebuilt app pending.
Updated: 2026-11-16
Code: `internal/settings`, `internal/desktop` (`settings.go`, `Status`), `internal/kagent` (`NewScoped`, `SetURL`), `internal/watch` (`Reset`), `cmd/pibot/main.go` (`endpoint`), `cmd/pibot/frontend/` (`index.html` footer, `app.js`, `settings.html`, `settings.js`)
Builds on: [005 desktop service](../005-desktop-service/design.md), [006 desktop app](../006-desktop-app/design.md), [107 blue/green](../107-argocd-blue-green/design.md)

## 1. Context and problem

See [brief.md](brief.md). Today `Settings.KagentURL` is a single URL. `desktop.SaveSettings(url)` saves it, calls `kagent.Client.SetURL` and emits `settings`, and `app.js` then resets and restarts. The watcher and the tray share that client, so they follow the switch. There's no proxy setting: `grpcweb` uses a plain `http.Client`, so only `HTTPS_PROXY` from the environment applies, and a Finder-launched `.app` doesn't have it.

## 2. Goals and non-goals

As in the brief. In short: named profiles (name, URL, proxy), a one-click switch from the footer, management in Settings, and a clean reset on switch.

## 3. User-visible behaviour

**Footer selector (bottom left).** Today the footer reads `user · host` with a ⚙. It becomes a button reading `● <profile name> · <user>`, where the dot is green when connected, red on error and grey while connecting. The host shows in the tooltip, along with `via <proxy host>` when a proxy is set. A click opens a menu that pops upward:

```text
  ✓ Blue            kagent.example.ts.net
    Green           kagent-green.example.ts.net
    Tunnel          127.0.0.1:18083 · via —
    Local           pibot-local…
  ─────────────────
    Manage profiles…
```

- Choosing a profile switches at once, with the same reset as today's endpoint save: the turn stops, the screen pane closes, and agents reload. A turn that is streaming is stopped first. The menu says so ("Switching stops the running reply") only when one is running.
- Arrow keys, Enter and Esc work. The menu closes on outside click.
- "Manage profiles…" opens Settings. ⚙ stays next to the selector.
- When `-url` or `PIBOT_KAGENT_URL` is in effect, the button reads `<host> (from flag|env)`. The menu still lists the profiles, and picking one switches the running app, as Save does today.

**Settings → Profiles** (replaces the "kagent endpoint" section):

- A list of profiles: name, URL, proxy summary, and **Use**, **Edit** and **Remove** (two clicks) on each. The active one is marked.
- An Add/Edit form:
  - **Name** (1–40 characters, unique).
  - **kagent URL** (validated by `NormalizeURL`).
  - **Proxy**: `None` (direct, ignoring the environment; the default since 2026-11-16) | `System` (from the environment; the default before 2026-11-16) | `Custom` with a URL: `http://`, `https://` or `socks5://host:port`, optionally with `user:pass@`.
  - **Test** connects through the given proxy without saving.
  - **Save** stores the profile; it switches only if that profile is active.
- **Default** is always first. It is built in, uses `kagent.DefaultURL` with proxy `None` (was `System` until 2026-11-16), can't be removed, and only its proxy is editable.
- Proxy credentials are never shown again, the way the agent computer token is handled. The list shows `via user@host:port` with no password, and an empty password field on Edit keeps the saved one.

**Tray:** unchanged. It follows the client.

## 4. Design

### 4.1 Settings file

```json
{
  "profiles": [
    {"id": "p-3f9a", "name": "Green", "kagentUrl": "https://kagent-green.example.ts.net", "proxy": {"mode": "system"}},
    {"id": "p-71c2", "name": "Tunnel", "kagentUrl": "http://127.0.0.1:18083", "proxy": {"mode": "none"}},
    {"id": "p-a0d4", "name": "Office", "kagentUrl": "https://kagent.example", "proxy": {"mode": "custom", "url": "socks5://user:secret@10.0.0.5:1080"}}
  ],
  "activeProfile": "p-3f9a",
  "defaultProxy": {"mode": "system"}
}
```

- `settings.Profile{ID, Name, KagentURL, Proxy}` and `settings.Proxy{Mode, URL}`. `ID` is random (`p-` + 4 bytes hex), so renaming keeps the active selection.
- The id `default` is reserved for the built-in profile, and its proxy is stored in `defaultProxy`.
- `settings.NormalizeProxy(raw)` accepts the schemes `http`, `https` and `socks5`. A host and port are required; path, query and fragment aren't allowed.
- **Migration on Load:** if `kagentUrl` (old field) is set and `profiles` is empty, Load returns one profile named after the host, active. The next Save writes the new shape and drops `kagentUrl`. An older PiBot reading the new file falls back to the default URL (acceptable, noted in rollout).

### 4.2 Proxy in the client

- `kagent.NewScoped(url, token, opts...)` gains a `kagent.WithTransport(http.RoundTripper)`, and `SetURL(url)` becomes `SetEndpoint(url string, rt http.RoundTripper)`. `grpcweb.Client.HTTP` gets `&http.Client{Transport: rt}`.
- `desktop.Transport(p settings.Proxy) (http.RoundTripper, error)` clones `http.DefaultTransport` and sets `Proxy` to:
  - `nil` for `none`;
  - `http.ProxyFromEnvironment` for `system`;
  - `http.ProxyURL(u)` for `custom`. The stdlib handles `socks5://` (since Go 1.9, through `x/net/proxy` vendored in `net/http`), so no new dependency.
- Only kagent traffic goes through the profile's proxy. The agent computer and Langfuse keep their clients (non-goal).
- A `ws://` screen stream from the webview can't use a Go-side proxy anyway, so this has no effect on that path.

### 4.3 Service API (Wails-bound)

| Method | Does |
|---|---|
| `Profiles() ProfilesView` | The list (Default first), the active id, the source (`flag`, `env`, `profile`). Proxy URLs come back with the password removed, plus `proxyCredsSet`. |
| `SaveProfile(p ProfileInput) (ProfilesView, error)` | Add (empty id) or update. A password left empty keeps the saved one. Switches the client if `p.ID` is active. |
| `RemoveProfile(id) (ProfilesView, error)` | Not allowed for `default`. Removing the active profile switches to Default. |
| `UseProfile(id) (ProfilesView, error)` | Saves `activeProfile`, builds the transport, `SetEndpoint`, resets the watcher, emits `settings`. |
| `TestProfile(p ProfileInput) Status` | Dials with `SettingsConfig.Dial(url, rt)` and calls `User`. |

- `SaveSettings(url)` is removed. Its only caller is `settings.js`.
- `Status` gains `profile` (name) and `proxy` (host only).
- `saveMu` still serialises load-modify-save.

### 4.4 Switching and the watcher

- `watch.Watcher.Reset()` clears `seen`, `unseen`, `alerts` and `lastErr`, and sets `seeded=false`. The first poll against the new server then only seeds, as at start-up, instead of raising an alert for every recent run (up to 5 × 44).
- Old alerts are dropped: their session ids belong to the other server.
- `UseProfile` calls it after `SetEndpoint`, and `SaveProfile` does too when it changes the active URL. Today's `SaveSettings` has the same bug; this fixes it.
- The tray's unread count refreshes on `settings` (it already does `refreshAgents`, and `refreshAlerts` gets added).
- Local session logs (spec 111) are keyed by session id and are unaffected. `meta.json` gets `endpoint` so a log can be traced to its server.

### 4.5 Launch precedence

`endpoint()` in `main.go`: `-url`, then `PIBOT_KAGENT_URL` (both with proxy `-proxy`, else `PIBOT_KAGENT_PROXY`, else `none`), then the active profile, then Default. `KAGENT_TOKEN` keeps its scoping: it goes to the launch host and the default host only.

### 4.6 Failure modes

- An unreachable profile shows a red dot and `Cannot reach kagent: …` in the tooltip, and the menu still works for switching back.
- A bad proxy URL can't be saved (form error). A proxy that refuses connections shows as a connection error that names the proxy.
- An `activeProfile` that is gone from the list (hand-edited file) falls back to Default and is logged.

## 5. Security and privacy

- Proxy credentials live only in the 0600 settings file and the Go process. They're stripped from every view and from logs (`log.Printf` prints the host only), the same rule as the agent computer token and the Langfuse key.
- `KAGENT_TOKEN` is never sent to a profile's host unless it is the launch or default host (unchanged), and never to the proxy.
- A custom proxy sees kagent traffic. Over `https://` kagent URLs it sees only CONNECT; over `http://` it sees everything. Settings warns when an `http://` kagent URL is paired with a custom proxy.
- A2A on 8083 stays reachable only on the tailnet or through a tunnel (AGENTS.md §4). Nothing here exposes it.

## 6. Test plan

- `internal/settings`: migration from `kagentUrl`, round-trip, the reserved `default` id, `NormalizeProxy` table tests.
- `internal/desktop`:
  - Add, edit (password kept), remove active → Default.
  - `UseProfile` switches a fake `Endpoint` and emits `settings`.
  - Views never contain the password.
  - `TestProfile` through an `httptest` HTTP proxy (counts CONNECT/requests) and with mode `none` ignoring `HTTPS_PROXY`.
- `internal/watch`: after `Reset`, the next poll raises no alerts.
- `cmd/pibot`: the `endpoint()` precedence table.
- Manual, in the rebuilt `.app`:
  - Default → Tunnel (`http://127.0.0.1:18083` with the SSH tunnel up) → back to Default, with agents reloading and no alert flood.
  - A SOCKS profile through `ssh -D 1080 k3s`, which reaches the kagent UI over the tailnet from k3s.

## 7. Rollout and rollback

- App-only change. Nothing in the cluster is touched.
- **Rollout:** the first launch migrates `settings.json`.
- **Rollback:** an older build ignores `profiles` and uses the default URL. Re-enter the URL there, or restore `settings.json` from the backup that the migration writes once (`settings.json.pre-113`).

## 8. As built (2026-11-16)

Where the code differs from §3–§7, and why:

- `kagent.Client.SetURL` stays, as a wrapper for `SetEndpoint(url, nil)`, because `pibot-probe` and the tests use it. There is no `kagent.WithTransport`: callers call `SetEndpoint` after `NewScoped`.
- A migrated profile gets the fixed id `p-migrated`, not a random one. Until the next Save, every Load migrates again, and the profile in use must keep the same id across those loads.
- The `meta.json` `endpoint` field (§4.4) is not added yet: `internal/sessionlog` (spec 111) isn't on `main` yet. Add it when 111 lands.
- `Status.source` is also returned, so the footer can say "(from -url)" or "(from env)".
- A switch that starts while a reply streams stops the reply first.
- With spec 112 merged, a switch also drops the Substrate dashboard cache and refetches the dashboards, so they never show the old server.
- Tests:
  - `internal/settings/profiles_test.go`: migration and backup, `NormalizeProxy`, redaction.
  - `internal/desktop/profiles_test.go`: add, use, edit keeping the password, remove; Default proxy only; the flag source; a real request through an `httptest` HTTP proxy.
  - `internal/watch` `TestResetSeedsAgainForAnotherServer`.
  - `cmd/pibot` `TestEndpointPrecedence`.
- Launch checked: the bundled binary with a throwaway settings file logged `kagent endpoint http://127.0.0.1:18083 (from profile, no proxy)`.
- UI checked in Chrome: the frontend was served with a stub Wails runtime that keeps the profiles in memory (not the real service). Checked: the footer for a working, unreachable and Default profile; the upward menu with the check mark, host and proxy; switching by click and by keyboard (ArrowUp, Enter); the Settings list, editing a SOCKS profile (URL shown without the password, with the saved-password note) and the two-click Remove. This found and fixed a CSS clash with the global `.who` class (now `.profile-who`). Still to check by hand in the real app: a real switch against the cluster, and a real SOCKS proxy.

## 9. Open questions

1. Should the agent computer URL/token (and Langfuse) become per profile? Green comes up with its agent computer off, so blue's stays usable in v1. Recommend: later, when green is cut over.
2. Should the tray have a "Profile" submenu too? Recommend: not in v1; the footer is enough.
3. ~~Should `-url`/env also accept a proxy?~~ Resolved 2026-11-16: yes, `-proxy` and `PIBOT_KAGENT_PROXY` (§4.5).

## Change 2026-11-16: no proxy by default

At the user's request an empty proxy mode now means **None** (direct), not System: the built-in Default profile, a launch with `-url` / `PIBOT_KAGENT_URL` and no proxy flag, and a new profile form all start at None. A mode saved explicitly as `system` (for example by the pre-113 migration) keeps reading the environment. `-proxy system` still selects it.
