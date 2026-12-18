# 007 Agent computer: shared desktop, tailnet viewer and app window

Status: Implemented
Updated: 2026-11-15
Covers:
- [deploy/agent-computer-ingress.yaml](../../deploy/agent-computer-ingress.yaml)
- [deploy/egress.yaml](../../deploy/egress.yaml) (`mcp-desktop-egress`, lines 119-138)
- [deploy/roster.yaml](../../deploy/roster.yaml) and [internal/roster/roster.go](../../internal/roster/roster.go) (the `mcp-desktop` tool name)
- [internal/settings](../../internal/settings/) (`AgentComputerURL`, `AgentComputerToken`, `DefaultAgentComputerURL`)
- [internal/desktop/settings.go](../../internal/desktop/settings.go) (`SaveAgentComputer`, `AgentComputerLink`, `Settings`)
- [cmd/pibot/main.go](../../cmd/pibot/main.go) (the "Agent computer" window, tray item, `open-agent-computer` event)
- [cmd/pibot/frontend/settings.html](../../cmd/pibot/frontend/settings.html), [settings.js](../../cmd/pibot/frontend/settings.js), [app.js](../../cmd/pibot/frontend/app.js) (`agentComputerCard`, `openAgentComputerInBrowser`)

This is an as-built spec. It describes what the code and manifests do on 2026-11-14, not what they should do. Anything inferred is marked "inferred". Disagreements with other docs are in "Open questions". Related: [spec 005](../005-desktop-service/design.md) (the Go service and the settings file) and [spec 006](../006-desktop-app/design.md) (windows, tray, frontend); [AGENTS.md](../../AGENTS.md) (the "Agent computer" bullets in section 4 and section 8); [docs/ARCHITECTURE.md](../../docs/ARCHITECTURE.md) lines 185-188 and 215-221; [docs/TOOLS.md](../../docs/TOOLS.md) lines 253-262.

Out of scope:
- The `mcp-desktop` Deployment, Service, RemoteMCPServer, SandboxTemplate and the `desktop-gw` code. They come from the external repo `tmp/mcp-desktop-demo` (git-ignored, not pi-bot code). Section 4.1 lists only the contract pi-bot relies on.
- Screenshot previews in chat and Media in the agent panel's Library. Another spec update covers them. The boundary is in section 4.7.

Extended by [103](../103-agent-computer-split-view/design.md): the screen opens as a split pane in the chat window (`screen.js`), and the separate `agent-computer` window is kept as **Pop out**.

## 1. Context and problem

Agents get a shared Chromium desktop through the MCP server `mcp-desktop` (67 tools for windows, mouse, keyboard and browser pages, per [docs/TOOLS.md:253](../../docs/TOOLS.md)). It is one Deployment in namespace `kagent`, not a per-session sandbox. A person needs two things around it:

- A way to look at the screen and take control, from the Mac, without `kubectl port-forward`.
- A way to see which agents use it and open that screen from the app.

The desktop's gateway (`desktop-gw`) serves a viewer page and an MCP endpoint on one port (8080), behind a bearer token. pi-bot adds a tailnet URL for that port, an egress grant so a BYO harness can reach it, and an app window that loads the viewer with the token supplied from Settings.

## 2. Goals and non-goals

Goals:

- The viewer is reachable on the tailnet at a stable HTTPS URL.
- The app opens the viewer in a window of its own, from an agent's panel, the tray, or Settings.
- The token is stored on the user's machine only, and is not returned to the UI after it is saved.
- Roster agents can list the server as a tool by name.

Non-goals:

- No embedding of the viewer in the main window (it cannot be framed, section 4.5).
- No token generation, rotation or fetch from the cluster. The user pastes it.
- No per-session desktop, no isolation between agents (inferred from the single Deployment: `replicas: 1` in the external `deploy/mcp-desktop.yaml`).
- No change to the `mcp-desktop` workloads. pi-bot does not label or manage them.

## 3. User-visible behaviour

- **Agent panel.** For an agent whose AgentTemplate lists the MCP server `mcp-desktop` (the Computer section, `app.js:526`), a card "Agent computer / Shared desktop · watch or take control" appears with two buttons: "Open screen" and a "↗" button. Other agents show no card.
- **Open screen** opens a separate window titled "Agent computer" (1296x860, minimum 640x440, background RGB 17,17,17). If it is already open, it is shown and focused.
- **↗** opens the viewer link in the default browser.
- **Tray.** The menu has "Agent computer…" between "Refresh agents" and "Settings…". It does the same as "Open screen".
- **No token saved.** "Open screen" and the tray item open the Settings window instead, with no message. "↗" shows a toast `no agent computer token yet: add it in Settings` and then opens Settings.
- **Settings, section "Agent computer".** Fields "Viewer URL" and "Token" (password input), buttons "Open screen" and "Save". After a save, the token field is cleared and its placeholder reads `saved (leave empty to keep)`; before, `paste the token`. Results show as `Saved.` or the error text. "Open screen" shows `Opened the agent computer window.` on success, or the error text.
- **Viewer.** The page itself (the external `html-client.html`) reads `#token=` from the URL, trades it for a single-use ticket, and streams the screen over a WebSocket. Closing the window ends the stream (as documented in AGENTS.md and main.go comments; the stream behaviour is the external code's).

## 4. Design

### 4.1 Contract with the external deployment

From `tmp/mcp-desktop-demo/README.md` ("Deploy to kagent") and `deploy/`, read for the contract only:

| Object | Name | What pi-bot relies on |
|---|---|---|
| Deployment, Service | `mcp-desktop`, port 8080 | One port serves the viewer (`/`), `POST /ticket`, `GET /ws/screen`, `GET /healthz` and `/mcp`. |
| RemoteMCPServer | `mcp-desktop` | URL `http://mcp-desktop.kagent.svc.cluster.local:8080/mcp`, `STREAMABLE_HTTP`, `headersFrom` header `Authorization` from Secret `mcp-desktop-auth` key `authorization`. |
| Secret | `mcp-desktop-auth` | Two keys: `token` (mounted into the pod) and `authorization` (the full `Bearer <token>`). Created out of band by the external `make deploy-secret`. pi-bot refers to it by name only. |
| SandboxTemplate | `mcp-desktop` | Per-session variant. pi-bot does not use it. |

In the external `desktop-gw` code read for this spec: `/mcp` and `POST /ticket` run behind `requireToken` (bearer compare); `GET /` and `GET /healthz` do not. The ticket TTL is 60 seconds and a ticket is single-use. The page is served with `frame-ancestors 'self'`, `Referrer-Policy: no-referrer` and `X-Content-Type-Options: nosniff`.

pi-bot did not create these objects, so they carry no `app.kubernetes.io/part-of: pi-bot` label ([AGENTS.md section 4](../../AGENTS.md)).

### 4.2 Cluster manifests owned by pi-bot

**Ingress `agent-computer`** (`deploy/agent-computer-ingress.yaml`), namespace `kagent`, label `part-of: pi-bot`:

- `ingressClassName: tailscale`, annotation `tailscale.com/proxy-group: kagent-ingress` (the proxy group that already fronts the kagent UI).
- One rule, path `/` (Prefix), backend Service `mcp-desktop` port 8080.
- `tls.hosts: [agent-computer]`. With the tailnet name this gives `https://agent-computer.example.ts.net` (the file header and `DefaultAgentComputerURL`). The tailnet name `example.ts.net` is not set in the manifest. Inferred: it comes from the proxy group's tailnet.
- The comment in the file says it was approved by the user on 2026-11-14.
- Because the Ingress forwards `/`, the MCP endpoint is exposed at `https://agent-computer.example.ts.net/mcp` as well as the viewer (the file header and AGENTS.md say so).

**EgressPolicy `mcp-desktop-egress`** (`deploy/egress.yaml:119-138`), namespace `kagent`, label `part-of: pi-bot`:

- One destination, origin `http://mcp-desktop.kagent.svc.cluster.local:8080`, `authentication.header: Authorization`, `secretKeyRef` Secret `mcp-desktop-auth`, key `authorization`. The gateway injects the header, so the BYO harness never holds the value (comment in the file).
- It is needed only for BYO harnesses (pi-go). The managed harnesses (claude, codex) get the credential from the RemoteMCPServer's `headersFrom` (comment in the file; AGENTS.md).
- No roster agent references it. The roster's `claude` has `egress: [coding-downloads-egress, kagent-api-egress]` and `codex` has `egress: [coding-downloads-egress]` (`roster.yaml` near lines 937 and 957). Per AGENTS.md the policy was attached to the `pi-go` Agent by hand, and `pi-go` is not a pi-bot object (not verified here, no cluster access).

### 4.3 Roster tool name

- `internal/roster/roster.go:73`: `knownTool` includes `"mcp-desktop": true`, so a roster `tools:` entry with that name validates. Unknown names are rejected (spec 001).
- `deploy/roster.yaml:942` (`claude`): `tools: [github-mcp, kagent-api, mcp-desktop]`. `deploy/roster.yaml:961` (`codex`): `tools: [github-mcp, mcp-desktop]`.
- The rendered AgentTemplate then lists the RemoteMCPServer `mcp-desktop` as a tool (rendering is spec 001's).
- The app reads tool names back with `internal/kagent/agent.go:63-68`: for each template tool with `mcp.server.name`, the name is added to `Agent.Tools`. `agentComputerCard` tests `a.tools.includes("mcp-desktop")` (`app.js:533`). So the card follows the server name in the template, not the roster.

### 4.4 Settings data flow

Stored fields (`internal/settings/settings.go`), JSON keys omitted when empty:

| Go field | JSON key | Default when empty |
|---|---|---|
| `AgentComputerURL` | `agentComputerUrl` | `DefaultAgentComputerURL` = `https://agent-computer.example.ts.net` |
| `AgentComputerToken` | `agentComputerToken` | none |

They live in the same file as the kagent URL: `<UserConfigDir>/pi-bot/settings.json`, directory mode 0700, file mode 0600, written to `settings.json.tmp` and renamed (`settings.Save`).

`Service.Settings()` (`internal/desktop/settings.go:50`) returns `SettingsView` with `agentComputerUrl` (saved URL, or the default when empty) and `agentComputerTokenSet` (bool). It never returns the token. It reloads the file on every call and ignores a load error (`saved, _ :=`), in which case it shows the default URL and `tokenSet=false`.

`Service.SaveAgentComputer(url, token)` (`settings.go:70`):

1. If `SettingsConfig.Path` is empty, return `settings are not available`.
2. Normalize `url` (empty means the default) with `settings.NormalizeURL`: trims space and one or more trailing slashes; requires `http` or `https` and a host; rejects credentials, query, fragment, and a path ending in `/api`. Error texts are those of `NormalizeURL` (for example `the URL must start with https:// or http://`).
3. Load the file, set the URL.
4. If `strings.TrimSpace(token)` is not empty, store it with a leading `Bearer ` removed. An empty token keeps the saved one. There is no way to clear a saved token from the UI.
5. Save, then return `Settings()`.

`Service.SaveSettings` (kagent endpoint) loads the file first and rewrites only `KagentURL`, so the agent computer fields survive (comment at `settings.go:151`, and the test below).

`desktop.AgentComputerLink(svc)` (`settings.go`) loads the file. It was a Service method until 2026-11-15, which Wails bound, so the webview could read the token; it is now a package function used only by `cmd/pibot`. With no saved token it returns `no agent computer token yet: add it in Settings`. Otherwise it returns `<url or default> + "/#token=" + url.QueryEscape(token)`. The URL is not re-normalized here; saved values already went through `NormalizeURL` unless the file was edited by hand.

### 4.5 The separate window, and why not an iframe

`cmd/pibot/main.go` defines `popOutComputer` (the ⧉ pop-out; since spec 103 the tray and "Open screen" go to `showComputer` and the split pane instead):

1. Call `desktop.AgentComputerLink(svc)`. On error, call `openSettings()` and return. The error text is not shown.
2. In `application.InvokeAsync`: if `computerWin` is nil, create a Wails window named `agent-computer`, title `Agent computer`, with `URL: link`, so the webview navigates straight to the remote viewer page. Then `Show()` and `Focus()`.
3. A `WindowClosing` handler clears `computerWin` when that window is the current one. It does not cancel the close, so the window is destroyed and a later open creates a new one (unlike the main and Settings windows, which hide).

The code comments give two reasons for a top-level window:

- `desktop-gw` sends `frame-ancestors 'self'`, so the page cannot sit in an iframe of the app (confirmed in the external `main.go` `servePage`).
- A top-level page keeps the token inside the app rather than in a browser.

The link is computed once, when the window is created. If the URL or token changes while the window is open, the open window is only shown again and keeps its old page until closed.

The viewer is a remote origin, not the embedded frontend. Whether Wails bindings are available to it is not checked here (inferred: the page does not use them).

### 4.6 Events and entry points

| Name | Direction | Handler |
|---|---|---|
| `open-agent-computer` | frontend to Go. Emitted by `app.js:535` (Open screen) and `settings.js:92` (Open screen in Settings) with `Events.Emit("open-agent-computer")`, no payload. | `main.go:169` calls `openComputer`. |
| `open-settings` | frontend to Go. Emitted by the screen pane when no token is saved and by the sidebar gear. (`openAgentComputerInBrowser` now only emits `browser-agent-computer`; Go opens Settings itself when there's no token.) | `main.go:136` calls `openSettings`. |
| tray "Agent computer…" | Go, `trayMenu.openComputer` (`main.go:174,312`) | same `openComputer` |

The `settings` event (spec 005) is not used by this feature: saving the agent computer fields emits nothing, and the card does not re-render.

`settings.js` "Open screen" first checks `agentComputerTokenSet` from `Settings()` to show the missing-token error, then emits the event; `main.go` calls `AgentComputerLink` as the real check.

The browser path: `openAgentComputerInBrowser` (and the screen pane's ↗) emits `browser-agent-computer`; `main.go` builds the link and calls `app.Browser.OpenURL`, so the token never passes through the webview, though it still goes to the default browser's address bar and history. With no token, Go opens Settings.

### 4.7 Boundary with screenshot previews

Images that agent-computer tools return (`get_desktop_state`, `get_browser_state`, `zoom`) are mapped by `internal/chat` and shown in chat and in the Library's Media view (AGENTS.md section 8). That path uses the chat transcript only. It does not use the viewer URL, the token or the `agent-computer` window, and is not specified here.

## 5. Failure modes

| Situation | Behaviour |
|---|---|
| No token saved, Open screen or tray | Settings window opens, no message (`main.go:146`). |
| No token saved, ↗ | Toast `no agent computer token yet: add it in Settings`, then Settings. |
| No token saved, Settings "Open screen" | Result line shows the same message, no window. |
| Invalid URL on save | Result line shows the `NormalizeURL` message; nothing is written. |
| Settings file has invalid JSON | `SaveAgentComputer` and `AgentComputerLink` return `settings <path>: <error>` (from `settings.Load`). A file that cannot be read for another reason, such as permissions, returns the raw OS error. `Settings()` hides both and shows defaults. |
| Settings path unknown (`UserConfigDir` failed, so `SettingsConfig.Path` is empty) | `SaveAgentComputer` returns `settings are not available`. `AgentComputerLink` calls `settings.Load("")`. `os.ReadFile("")` fails with a not-exist error, which `Load` treats as a missing file, so the result is the no-token message `no agent computer token yet: add it in Settings`. Read from `Load`; no test. |
| Wrong token | The window opens and the viewer's ticket request fails; the page reports `ticket request failed: <status>` (external `html-client.html`). pi-bot does not check the token. |
| Not on the tailnet, or `agent-computer` Ingress not Ready | The window shows the webview's load failure. pi-bot shows no error. |
| Desktop pod down | `/healthz` and the viewer fail; agents' calls to the RemoteMCPServer fail. Not detected by the app. |
| Token rotated in the cluster | Saved token fails until the user pastes the new one. Agents are unaffected: managed harnesses read `headersFrom`, BYO ones the egress `secretKeyRef`. Per the external README, rotation means deleting and recreating the Secret and restarting the Deployment. |
| Two agents or a person use the desktop at once | They share one screen and disturb each other (AGENTS.md). Nothing in pi-bot arbitrates. |

## 6. Security and privacy

- **Token storage.** The token is a plain string in `settings.json`, mode 0600, directory 0700, in the user config directory. It is not in the OS keychain. It is never written to the repo, a log, or a manifest. `log.Printf` in `main.go` does not print it.
- **Not returned to the UI.** `SettingsView` has only `agentComputerTokenSet`. The test checks that the JSON of `Settings()` does not contain the token. The token does cross into the webview once, as the argument of `SaveAgentComputer` typed in a password field, and it is built into the window URL in Go.
- **Fragment.** The token is in the URL fragment (`#token=`). Browsers do not send fragments in requests, so it does not reach the Tailscale proxy, the Ingress or `desktop-gw` logs as a URL. The page reads it in JavaScript and sends it as `Authorization: Bearer` in `POST /ticket`. `Referrer-Policy: no-referrer` is set by the page. The fragment can remain in the browser's history when the link is opened with ↗ (section 4.6), and in the Wails window's own navigation state (inferred).
- **Scheme.** `NormalizeURL` accepts `http://` as well as `https://`. With `http`, the token would go in clear text in `POST /ticket`. The default is `https`.
- **Tailnet only.** The Ingress uses the Tailscale operator, so the host exists only on the tailnet. No public route is created. Tailscale ACLs are outside this repo, so who on the tailnet can open the URL is not defined here.
- **Who can reach `/mcp`.** Anyone who can reach the host and presents the bearer token. The Ingress forwards all paths, so the MCP endpoint is on the same URL as the viewer (AGENTS.md reports `/mcp` gave 401 without the token and 200 with it). In the cluster, any pod that can reach the Service can call `http://mcp-desktop.kagent.svc.cluster.local:8080/mcp` with the token; the egress policy and `headersFrom` keep the value out of agent sandboxes but do not restrict which agents can use the server.
- **Viewer page without a token.** In the external code, `GET /` is served without the token check; only `POST /ticket` and `/mcp` need it (section 4.1). The page itself holds no secret (inferred).
- **What the token grants.** Control of the desktop: windows, keyboard, mouse and Chromium. AGENTS.md records that the browser tools run with `--grant existing-profile`. Anything logged in inside that Chromium profile is reachable by whoever holds the token or any agent that has the tool. It is not cluster-admin by itself, but this desktop sits in the `kagent` namespace network, so a compromised page or agent action may be a step toward cluster services (inferred, not tested).
- **Cluster-admin-adjacent tools.** Agents with `mcp-desktop` often also have `kagent-api` or `kagent-tool-server`, whose ServiceAccount is cluster-admin by default ([docs/ARCHITECTURE.md](../../docs/ARCHITECTURE.md), "Talking to Kubernetes"). The claude roster agent has `kagent-api`. Prompt injection from a web page the shared browser opens can therefore matter more than for a desktop alone (inferred).
- **Personal data.** Screens may show private mail, calendar or finance pages. This spec contains none. Screenshots in chat are in the other spec's scope.
- **Secret handling in docs.** `settings.html:36` shows a `kubectl ... get secret mcp-desktop-auth -o jsonpath='{.data.token}' | base64 -d` hint. It prints the value in a terminal, so it is the user's choice to run it. This spec does not repeat any value.

## 7. Test plan

Existing tests:

- `internal/desktop` `TestAgentComputerSettings` (`desktop_test.go:249`): `AgentComputerLink` errors with no token; `SaveAgentComputer("", "Bearer s3cret")` sets `AgentComputerTokenSet` and the default URL; the link is `<default>/#token=s3cret`; saving a new URL with an empty token keeps the token; `SaveSettings` keeps both fields; the JSON of `Settings()` does not contain the token.
- `internal/settings` `TestSaveLoadRoundTrip` checks mode 0600 and a missing file; `TestNormalizeURL` covers URL rules. Neither has agent computer fields in its cases (the round trip uses only `KagentURL`).
- Roster tests: `mcp-desktop` is accepted through `knownTool`. No test names it (grep found no `mcp-desktop` in `_test.go` files).

Gaps (nothing tests them):

- Token with surrounding spaces, or with only `Bearer ` (after `TrimSpace` the value is `Bearer`, so the prefix is not stripped and `Bearer` is stored as the token), or with characters that need escaping (`url.QueryEscape` encodes a space as `+`).
- A hand-edited settings file with a trailing-slash URL.
- `Settings()` when the file is corrupt.
- `openComputer`: window reuse, re-creation after close, fallback to Settings. `main.go` has no tests for it.
- `agentComputerCard`: shown only for `mcp-desktop` agents. No JavaScript tests exist (spec 006).
- Manifests: no test or `kubectl apply --dry-run=server` record for `agent-computer-ingress.yaml` or `mcp-desktop-egress` in the repo. AGENTS.md reports a live check from the Mac: healthz 204, viewer 200, `/mcp` 401 without and 200 with the token, WebSocket 101.

What proves it works on the cluster (manual, as AGENTS.md records): `curl` the three routes above; open the window from the app and see the desktop; with the tool listed, an agent lists windows through the RemoteMCPServer.

## 8. Rollout and rollback on the live cluster

Rollout (already done 2026-11-14 per AGENTS.md and file comments):

1. External: render and apply the `mcp-desktop` manifests and create Secret `mcp-desktop-auth` (the external README). Not pi-bot's step.
2. `kubectl apply -f deploy/agent-computer-ingress.yaml` and the `mcp-desktop-egress` policy in `deploy/egress.yaml`. Per section 7 of AGENTS.md, show `kubectl diff` and get the user's OK first.
3. Add `mcp-desktop` to a roster agent's `tools` and run `bin/pibot-sync -apply` (dry run by default).
4. In the app: Settings, Agent computer, paste the token, Save.

Rollback:

- Remove access: `kubectl -n kagent delete ingress agent-computer`. The tailnet URL goes away, agents are unaffected. The Tailscale device entry for the host may need deleting in the admin console (inferred).
- Remove the agent tool: delete `mcp-desktop` from the roster entry and `pibot-sync -apply`. `pibot-sync` never deletes, so check the rendered template (spec 001).
- Remove the egress grant: delete `mcp-desktop-egress` and detach it from the `pi-go` Agent, which pi-bot does not own.
- App: reinstall the previous build. The two extra keys in `settings.json` are ignored by older builds (unknown JSON keys are dropped on the next save by an older build, inferred from `encoding/json` into a struct without those fields).
- Token compromise: rotate as in section 5 and clear the saved value in `settings.json` by hand, because the UI cannot clear it.

## 9. Open questions

Disagreements between code and docs (the code is documented above; docs not edited):

1. [`docs/TOOLS.md:262`](../../docs/TOOLS.md) says `mcp-desktop` has "no agent uses it yet". The roster has it on `claude` ([`roster.yaml:942`](../../deploy/roster.yaml)) and `codex` ([`roster.yaml:961`](../../deploy/roster.yaml)), and [`docs/TOOLS.md:253-255`](../../docs/TOOLS.md) says claude, codex and pi-go use it.
2. [`deploy/agent-computer-ingress.yaml`](../../deploy/agent-computer-ingress.yaml) (line 6-7 of the comment) says `desktop-gw` "still requires the token on every route except /healthz". In the external `desktop-gw/main.go` the `GET /` viewer page and `GET /host-demo` are served without `requireToken`; only `POST /ticket` and `/mcp` are checked. The viewer page is therefore reachable without the token by anyone on the tailnet, though it shows nothing without a ticket (inferred).
3. [`docs/ARCHITECTURE.md:215-221`](../../docs/ARCHITECTURE.md) and AGENTS.md say pi-go uses `mcp-desktop` and `mcp-desktop-egress` is attached to it. Neither is in `deploy/roster.yaml` (pi-go is not a roster agent), and `mcp-desktop-egress` is not referenced by any roster entry, so `pibot-sync` does not reproduce that attachment. It rests on a manual patch (AGENTS.md section 4 "Agent computer").
4. [`cmd/pibot/main.go:138-141`](../../cmd/pibot/main.go) says a top-level window "keeps the token in the app instead of a browser". The same file's feature has the ↗ button ([`app.js:543-550`](../../cmd/pibot/frontend/app.js)) that hands the token to the default browser, and [`docs/ARCHITECTURE.md:187-189`](../../docs/ARCHITECTURE.md) mentions only the window.
5. [`settings.html:30`](../../cmd/pibot/frontend/settings.html) says "Open its screen viewer from an agent's panel or the tray". The panel card appears only for agents whose template lists `mcp-desktop` (`app.js:533`); the tray item is always shown ([`main.go:312`](../../cmd/pibot/main.go)). Neither doc says the card depends on the template, so a `pi-go` card shows only after the manual patch.

Questions about the code (no change made):

6. `showComputer`, `popOutComputer` and the ↗ path (`browser-agent-computer`) all open Settings on a missing token with no explanation. Since 2026-11-15 the ↗ path no longer shows a toast either, so the paths agree; whether Settings should say why it opened is still open.
7. The window URL is fixed at creation ([`main.go:151-153`](../../cmd/pibot/main.go)). A changed token or URL is applied only after the window is closed and reopened. Should reopening navigate an existing window to the new link?
8. A saved token cannot be cleared from Settings ([`settings.go:86-88`](../../internal/desktop/settings.go)); an empty field means keep. Is that wanted for the rotation case?
9. `Settings()` ignores a corrupt settings file ([`settings.go:55`](../../internal/desktop/settings.go)) and shows the default URL with no token, while the save and link paths return the error. The view can say "not set" while the file holds data.
10. `url.QueryEscape` is used for a fragment ([`settings.go:108`](../../internal/desktop/settings.go)); a space becomes `+`. Tokens are expected to be URL-safe, so this is harmless today. Is `PathEscape` or no escaping better?
11. `NormalizeURL` accepts `http://` for the viewer ([`settings.go:77`](../../internal/desktop/settings.go) with `NormalizeURL` at `settings.go:71-89` of `internal/settings`). Should the agent computer URL require `https`?
12. Saving agent computer settings emits no event ([`settings.go:70-93`](../../internal/desktop/settings.go)), so an open agent panel does not change. There is nothing in the panel that depends on the token, so this may be fine.
13. Token storage is a 0600 file, not the OS keychain. Should it move to the keychain, as cluster tokens never are stored by pi-bot at all (AGENTS.md section 2)?
14. `DefaultAgentComputerURL` hard-codes the tailnet name ([`settings.go` in `internal/settings`](../../internal/settings/settings.go)). There is no flag or environment override like `PIBOT_KAGENT_URL`; Settings is the only way to change it.
15. The label `app.kubernetes.io/part-of: pi-bot` on the Ingress and EgressPolicy makes them subject to the prune rule in AGENTS.md section 4, yet `pibot-sync` only renders roster kinds (spec 001). Confirm that neither is pruned (not verified: no cluster access, and the prune code was not re-read for this spec).
