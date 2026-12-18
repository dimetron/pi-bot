# 108 Agent computer sign-ins: sync cookies from the Mac's browser into the agent computer

Status: Approved
Updated: 2026-11-15
Covers (planned):
- `internal/browsercookies/` (new: read and decrypt the Mac's Chrome cookie store)
- `internal/desktop/signins.go` (new Wails-bound calls), `internal/settings` (chosen domains)
- `cmd/pibot/frontend/settings.html`, `settings.js` (Sign-ins section), `app.js` (agent computer card)
- `tmp/mcp-desktop-demo/desktop-gw/cookies.go` (new: `/cookies` endpoints over CDP), `agent-computer-proxy` (carry cookies across sandbox replacement)

Extends [spec 007](../007-agent-computer/design.md), [101](../101-agent-computer-in-substrate/design.md), [103](../103-agent-computer-split-view/design.md) and [104](../104-agent-computer-clipboard/design.md).

## Context and problem

Agents that use the agent computer (`mcp-desktop`) open sites logged out. Today there are two ways to sign them in. One is to take control in the split view and log in to every account by hand, which has to be repeated whenever the sandbox is replaced: at least daily, because its 24 h TTL drops `/data/chrome`. The other is to give the agents passwords or tokens.

The user wants it to work like the built-in browsers of the Claude desktop app or Orca IDE: the agent's browser is already signed in to the user's accounts. The user asked for this explicitly, for their own accounts, in their own local setup: one Mac, one k3s box, one tailnet, no other users. Syncing existing session cookies means no passwords or API keys are shared with agents, and the user doesn't have to log in again on another device.

## Goals and non-goals

Goals:
- From PiBot, pick a Mac browser profile and the sites (cookie domains) to share. **Sync now** copies those cookies into the agent computer's Chromium.
- Sign-ins survive sleep/wake (already true, since `/data` survives suspend) and sandbox replacement at TTL (new).
- Optionally re-sync automatically when PiBot sees the computer wake into a fresh sandbox, so sessions the Mac refreshed are carried over.
- **Remove sign-ins** clears those domains from the agent computer in one click.
- Cookie values never reach JavaScript, logs, git, settings files or the kagent API.

Non-goals:
- Passwords, passkeys, autofill or 1Password (spec 104 covers typed passwords).
- Syncing back from the agent computer to the Mac.
- Safari, Firefox or Arc in v1. Chrome-family browsers on macOS share one format, so Brave and Edge are a small follow-up.
- Windows and Linux PiBot builds (different cookie encryption). The section shows "macOS only" there.
- Per-agent browsers. It's still one shared desktop (spec 007).

## User-visible behaviour

**Settings → Agent computer → Sign-ins:**
1. **Browser profile:** a dropdown listing the Chrome profiles found (`Default`, `Profile 1`, `Profile 3`, shown with Chrome's own profile names from `Local State`).
2. **Sites:** a searchable list of the cookie domains in that profile (eTLD+1 grouped, e.g. `google.com` covers `.google.com`, `mail.google.com`, `accounts.google.com`). It shows a cookie count, never values. Tick the sites to share. The list of ticked sites is saved; cookies aren't.
3. **Sync now:** the first time, macOS asks to allow PiBot to use "Chrome Safe Storage" in the Keychain ("Always Allow" stops the prompt). The result says "Synced 143 cookies for 6 sites", or lists the sites that failed.
4. **Sync when the computer starts fresh** (switch, off by default).
5. **Remove from agent computer:** deletes all cookies for the ticked sites there.

**Agent computer card** (chat panel, spec 101): a row "Signed in: google.com, github.com, +4" that folds open to the full list, laid out like the Instructions row below it (2026-11-15, user request). It's the domain list desktop-gw reports, with a ↻ to sync now.

There's a warning under the Sites list that stays visible: "Every agent that uses the agent computer, and anyone with its link, acts as you on these sites."

## Design

```text
PiBot (Go, macOS)                                     agent computer sandbox
 internal/browsercookies                               desktop-gw
  copy Chrome "Cookies" SQLite → temp                   POST   /cookies           ──CDP──▶ Chromium (127.0.0.1:9222)
  key: security find-generic-password                    GET    /cookies/domains          Storage.setCookies / getCookies
       -s "Chrome Safe Storage" -w                       DELETE /cookies?domain=…          Network.deleteCookies
  PBKDF2-SHA1(key,"saltysalt",1003) → AES-128-CBC
  filter by chosen domains, map to CDP CookieParam
 internal/desktop.SyncSignIns ──HTTPS (tailnet Ingress, Bearer token)──▶ agent-computer-proxy ──▶ desktop-gw
```

### Mac side (`internal/browsercookies`, pure Go, testable without Chrome)
- Copy `~/Library/Application Support/Google/Chrome/<profile>/Cookies` (plus `-wal` if present) to a temp file, because Chrome holds a lock on the live file. Open the copy read-only with `modernc.org/sqlite` (pure Go, new dependency for the app module, see below), then delete the copy.
- Key: `/usr/bin/security find-generic-password -w -s "Chrome Safe Storage" -a Chrome`, through `os/exec` with no shell. The key stays in memory for that one sync only.
- Decrypt `encrypted_value`:
  - The `v10` prefix means AES-128-CBC, IV of 16 spaces, PKCS#7 padding.
  - When the DB's `meta.version` ≥ 24, the plaintext starts with SHA-256(host_key) (32 bytes). Check it, then strip it.
  - If an unknown prefix or a bad checksum is found, skip that cookie and count it as failed. Never guess.
- Map each row to CDP `Network.CookieParam`:
  - Copy `name`, `value`, `domain` (`host_key`), `path`, `secure`, `httpOnly`, `sameSite` (−1/0/1/2 → unset/None/Lax/Strict), `expires` (Chrome epoch µs since 1601 → Unix s; session cookies stay session), `priority`, `sourceScheme`, `sourcePort` and `partitionKey` (CHIPS, `top_frame_site_key`).
  - Expired cookies are dropped.
- Domain matching: a ticked site `example.com` matches `host_key` `example.com`, `.example.com` and any `*.example.com`. Matching uses a small built-in public-suffix list for grouping only (no new dependency): `co.uk`-style suffixes plus the common ones. A domain the list doesn't know groups by its last two labels. That's inferred to be good enough for one user's sites, so verify it against the actual profile.

### Transport and the agent computer
- `desktop.SyncSignIns(profile)` runs entirely in Go and posts `{"cookies":[...]}` to `https://agent-computer…/cookies` with the saved token (as with the ticket in spec 103). The frontend gets only counts and domain names. Like `AgentComputerLink`, the payload never crosses the Wails bridge.
- If the computer is asleep, the sync wakes it, the same as any request through agent-computer-proxy (spec 101).
- New **desktop-gw** endpoints, all behind `requireToken`:
  - `POST /cookies`: at most 2 MiB and 5000 cookies. It calls CDP `Storage.setCookies` on the browser target, through the loopback DevTools endpoint (`/json/version` → `webSocketDebuggerUrl`). Reply: `{set, failed:[{domain, reason}]}`.
  - `GET /cookies/domains`: `Storage.getCookies`, reduced to `{domain: count}`. Values are never returned.
  - `DELETE /cookies?domain=example.com`: `Network.deleteCookies` for every matching cookie.
  - The request log records the method, the domain count and the status only.
- **Across sandbox replacement (TTL).** Before agent-computer-proxy deletes the old sandbox, it calls `GET /cookies/export` on the old desktop-gw (an internal route reachable only through the proxy's tunnel: a separate token that's never exposed through the Ingress) and `POST /cookies` on the new one. The cookies are held only in the proxy's memory during the handoff. If the proxy restarts mid-handoff, the sign-ins are lost, and PiBot's auto-sync (if on) or a manual sync restores them.
- The Chromium deny list (`URLBlocklist`, `agent-computer-sites`) and the egress allow list still apply. A cookie for a site the computer can't reach is set but never used.

### Dependencies (record in root AGENTS.md §3)
- `modernc.org/sqlite`, in the root module, for the desktop app only. It's pure Go, no cgo. The app already needs cgo for Wails, but the reader shouldn't add more. stdlib `crypto/aes`, `crypto/cipher`, `crypto/sha1`, `crypto/sha256`; PBKDF2 is ~15 lines in house (or `golang.org/x/crypto/pbkdf2`, already in the module graph indirectly).
- desktop-gw: a CDP client over its existing websocket dependency, with no new module.

### Failure modes

| Failure | Effect | Handling |
|---|---|---|
| Keychain access denied | Nothing synced | Error "PiBot needs access to Chrome Safe Storage in Keychain"; nothing is sent |
| Chrome changes its cookie format | Cookies skipped | Counted as failed with reason `unknown format`; unit tests pin the known formats |
| A site binds sessions to the device or IP (Google, banks) | The session is rejected or the account is flagged as a new sign-in | Shown as a known limitation; the user can remove that site. Inferred, verify per site |
| desktop-gw is an older image without `/cookies` | 404 | "The agent computer doesn't support sign-ins yet", the same pattern as spec 104 |
| Sync while an agent is browsing | The page sees new cookies on the next request | Acceptable; no lock |

## Security and privacy

This moves live session credentials for the user's own accounts to a machine where agents act. The user asked for it and it affects only their own accounts, but the design still keeps the exposure as small as it can:
- **Only ticked sites.** Nothing is synced by default, and the list is visible and editable.
- **Values stay in Go and in Chromium.** They aren't in JavaScript, settings, logs, git, the kagent API or Kubernetes Secrets. The proxy holds them only in memory during a TTL handoff.
- **Transport.** HTTPS over the tailnet (Tailscale Ingress), with the existing Bearer token. The export route never goes out through the Ingress.
- **Who can use them:**
  - Every agent with the `mcp-desktop` tool (claude, codex, pi-go), and anyone with the viewer link and token.
  - A prompt-injected page could make an agent act in a signed-in account. The warning in the UI says so, and the user can narrow agents' access by not giving them `mcp-desktop`.
  - Root AGENTS.md rules stay in agent prompts: never send, accept, decline or reply on the user's behalf.
- **Keychain.** Uses macOS's own consent prompt. The key is read per sync and never stored.
- **Remove sign-ins** is one click and also runs when the user turns the feature off.

## Test plan

- `browsercookies` (unit, no Chrome):
  - A fixture SQLite DB built in the test with known plaintexts, encrypted the way Chrome does (`v10`, with and without the SHA-256 host prefix, meta version 23 and 24).
  - Checks decrypt, the domain grouping table, the `sameSite`, expiry and partition mapping, expired and unknown-prefix cookies, and that the temp copy is removed.
  - The Keychain lookup is behind an interface, faked in tests.
- `desktop` (`httptest`): `SyncSignIns` posts the right payload with the token, and the result the frontend sees has no values (assert on the JSON). It also covers the 404 message from an old gateway.
- desktop-gw: `/cookies` handlers against a fake CDP websocket (set, domains, delete, size limits, token required, export route not on the public mux).
- Manual check, on the user's Mac:
  1. Tick `github.com`.
  2. Sync.
  3. Ask claude to open `github.com` on the agent computer; it shows the user signed in.
  4. Remove; reload shows signed out.
  5. Force a sandbox replacement (`/computer/sleep` plus a TTL override in the proxy); github stays signed in.

## Rollout and rollback

1. App: build and ship with the section off until a profile is chosen. No cluster change is needed for the app part.
2. desktop-gw and the proxy:
   - Build new images on k3s.
   - Patch SandboxTemplate `mcp-desktop` and the `agent-computer-proxy` Deployment by digest, after `kubectl diff` and the user's OK. Back up to `/tmp/…before-signins.yaml` on k3s first.
   - The running sandbox keeps its old image until TTL (spec 104 has the same caveat), or the user approves an early replacement.
3. Rollback: Remove sign-ins in the app, then restore the previous template and Deployment digests from the backups.

## Open questions

1. **Browser.** Chrome only in v1, and which profile is the default? Brave and Edge are the same code with another Keychain service name and path.
2. **Auto-sync:** off by default (recommended), or on?
3. **TTL handoff in memory only**, or also an opt-in encrypted copy in a Secret so sign-ins survive a proxy restart? Recommended: memory only, plus PiBot auto-sync.
4. **Which agents get the signed-in browser.** Today it's all three coding agents. Do you want an option where only some agents get `mcp-desktop` while sign-ins are on?

Approved by the user on 2026-11-15 ("approve"), with the recommended answers: (1) Chrome on macOS, defaulting to the `Default` profile; (2) auto-sync off by default; (3) TTL handoff in memory only; (4) every agent with `mcp-desktop` gets the signed-in browser, with the UI warning.

## Implementation notes (2026-11-15)

Plan steps 1 to 5 are coded and unit-tested. The desktop-gw and agent-computer-proxy images aren't built or deployed yet (plan steps 4 and 5 need the user's OK). Where the code differs from the design above:
- **Delete.** `Network.deleteCookies` isn't available on the browser target, so `DELETE /cookies` re-sets each matching cookie with an expiry in the past through `Storage.setCookies`.
- **Bad cookies.** If Chromium rejects a `Storage.setCookies` batch, desktop-gw retries cookie by cookie. Only the bad ones are reported in `failed`.
- **`GET /cookies/domains`** returns a flat `{"<cookie domain>": count}`. PiBot groups the domains into sites.
- **Export token.** The proxy makes one per sandbox when it starts that sandbox's desktop. It passes the token as `GW_COOKIE_EXPORT_TOKEN`, and desktop-gw unsets it so the MCP server's children don't inherit it. Without one, `/cookies/export` returns 404.
- **Handoff order.** The handoff runs once the new desktop is healthy:
  1. If the old sandbox is asleep, the proxy resumes it and restarts its desktop. Chromium's profile is still on `/data`.
  2. It exports the cookies and imports them into the new desktop.
  3. It deletes the old sandbox, but only if the copy succeeded. Otherwise the old one expires on its own.
- **No Keychain prompt without a token.** Sync checks for the agent computer token before reading cookies, so a sync that can't be delivered never brings up the Keychain prompt.
- **Unticking removes.** Unticking a site and saving removes it from the agent computer. This is how "turning the feature off" is done.
- **Auto-sync trigger.** Auto-sync runs when `AgentComputerStatus` or `WakeAgentComputer` reports an awake sandbox the app hasn't checked yet, and that sandbox holds none of the ticked sites.
- **Second ↻.** A ↻ is also in the screen pane's bar, besides the one on the card.
