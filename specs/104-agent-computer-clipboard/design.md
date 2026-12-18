# 104: Copy, paste and paste password between the Mac and the agent computer

Status: Withdrawn (2026-11-15). The user asked to remove the Copy, Paste and Paste password buttons because they didn't work reliably. PiBot no longer sends `clip-*` or `type-secret`; the `⌘C`, `⌘V` and `⌥⌘V` shortcuts are gone. `desktop-gw/clipboard.go` is still in the running `mcp-desktop` image (`cua-clip`), but nothing calls it now; dropping it is a separate image change that needs the user's OK. Signing in is spec [108](../108-agent-computer-sign-ins/design.md) now. The text below is kept for the record.
Updated: 2026-11-15
Covers:
- [cmd/pibot/frontend/screen.js](../../cmd/pibot/frontend/screen.js), `index.html`, `style.css` (the screen pane, [103](../103-agent-computer-split-view/design.md))
- `tmp/mcp-desktop-demo/desktop-gw` (`input.go`, `screen.go`, a new `clipboard.go`): the gateway in the agent computer image ([007](../007-agent-computer/design.md), [101](../101-agent-computer-in-substrate/design.md)). That source is git-ignored here; the image is built on k3s.

## 1. Context and problem

The screen pane (103) sends mouse and keys to the agent computer, but text
can't move between the Mac and the desktop. To give Chromium a long URL, a
token or a snippet, you have to type it by hand. To get text out (an error
message, a code the agent found), you have to retype it from the picture.

desktop-gw has no clipboard. Its ADR says so on purpose: "No clipboard or file
transfer in the viewer". Typing pasted text as key events isn't a substitute:
the gateway only maps keysyms present in the remote keymap (US layout), so
Ukrainian text, emoji and most non-Latin-1 characters would be dropped, and
the viewer would have to guess which characters need Shift.

## 2. Goals and non-goals

Goals:
- **Paste**: put the Mac clipboard's text into the agent computer and paste it
  where the remote cursor is, in any language.
- **Copy**: bring the agent computer's clipboard text to the Mac clipboard.
- **Paste password**: type a secret from the Mac clipboard (for example one
  copied from 1Password) into the focused field, without it ever landing on the
  desktop's clipboard, in a log or in a toast.
- Three buttons in the pane toolbar, plus ⌘V / ⌘C / ⌥⌘V while in control.

Non-goals:
- Images, files or rich text (text only, UTF-8, capped at 256 KiB).
- Automatic two-way sync. Text moves only when you press a button or shortcut.
- Clipboard for agents: they already type with MCP tools.
- The pop-out window and the browser viewer (desktop-gw's own page) stay as
  they are.

## 3. User-visible behaviour

Toolbar, after **Take control**: `Copy`, `Paste` and `🔑` buttons (titles "Copy
from the computer", "Paste your clipboard into the computer", "Type your
clipboard as a password"; ⧉ stays the pop-out). All three are disabled while
watching only, because they change the remote desktop.

- **Paste** (button, or ⌘V while in control): reads the Mac clipboard text,
  sends it to the gateway, which makes it the desktop's clipboard and presses
  Ctrl+V. A toast says `Pasted 42 characters`. Empty clipboard: toast
  `Your clipboard has no text`.
- **Copy** (button, or ⌘C while in control): presses Ctrl+C on the desktop,
  waits 250 ms for the app to take the clipboard, then reads it and puts it on
  the Mac clipboard. Toast `Copied 42 characters`, or `Nothing was copied` when
  the desktop clipboard is empty.
- **Paste password** (🔑 button, or ⌥⌘V while in control): reads the Mac
  clipboard and has the gateway **type** it into the focused field, key by key.
  It never becomes the desktop's clipboard, so a later Ctrl+V, an agent reading
  the clipboard, or another viewer can't pick it up. Toast `Typed 16 characters`
  (never the text). Nothing is pressed after it: you press Enter yourself. The
  Mac clipboard is left alone (1Password clears it on its own timer).
- Today ⌘ shortcuts stay with PiBot (103). ⌘C and ⌘V become the exception while
  in control; other ⌘ shortcuts still stay with PiBot, and ⌘⎋ still releases.
- Text over 256 KiB is refused with a toast, both ways.

## 4. Design

### 4.1 Gateway (desktop-gw)

Two new viewer messages on the existing `/ws/screen` socket, accepted only on a
control ticket and when `GW_VIEW_ONLY` is unset (same gate as input):

```text
→ {"t":"clip-paste","text":"…"}     set CLIPBOARD to text, then Ctrl+V
→ {"t":"clip-copy","id":7}          Ctrl+C, then read CLIPBOARD
← {"t":"clip","id":7,"text":"…"}    reply, as a text frame (frames stay binary JPEG)
← {"t":"clip","id":7,"error":"empty"}
→ {"t":"type-secret","text":"…"}  type text into the focused window, no clipboard
```

`clipboard.go` uses the existing xgb connection, with no new packages or tools:

- **Owning CLIPBOARD** (paste): create a hidden window, `SetSelectionOwner`
  for `CLIPBOARD`, and answer `SelectionRequest` events for `UTF8_STRING`,
  `STRING`, `TEXT` and `TARGETS` by writing the text property and sending
  `SelectionNotify`. Text over 256 KiB is refused; INCR transfers aren't
  needed below the server's maximum request size, which is checked at start.
- **Reading CLIPBOARD** (copy): send Ctrl+C with XTEST, wait 250 ms (changed
  while building: a fixed wait instead of XFixes change events, which would
  need the extension set up; enough for Chromium in the test), then
  `ConvertSelection(CLIPBOARD, UTF8_STRING)` into a property on the hidden
  window and read it on `SelectionNotify` (2 s timeout). With nothing
  selected the app doesn't take the clipboard, so Copy returns what the
  clipboard already held.
- Ctrl+V and Ctrl+C go through the same keymap as viewer keys (Control_L plus
  `v`/`c`).
- **Typing a secret**: for each character, look up its keysym in the keymap;
  column 1 means press Shift around it. A character the layout lacks gets a
  spare keycode temporarily remapped to it (`ChangeKeyboardMapping`, the way
  `xdotool type` does), restored afterwards, so any Unicode password types.
  About 5 ms per key; capped at 1 KiB. The text is zeroed in memory after use
  (best effort in Go), never logged; the log line says `type-secret 16 chars`.
  While it types, viewer input is held back so your keys don't interleave.
- One line per request in the log: direction and byte count, never the text.

The ADR's "no clipboard in the viewer" line is replaced by this design and its
gate.

### 4.2 PiBot (screen.js)

- The Mac clipboard is read and written with the Wails runtime `Clipboard`
  (`Clipboard.Text()` / `Clipboard.SetText()`), which avoids the WebKit
  permission prompt `navigator.clipboard.readText` shows.
- `paste()`: `Clipboard.Text()`, size check, then `send({t:"clip-paste", text})`.
  First it releases held modifiers (so the user's ⌘ doesn't combine with the
  gateway's Ctrl+V).
- `copy()`: `send({t:"clip-copy", id})`, wait up to 3 s for the matching `clip`
  reply on the socket's text frames (today only the hello is text), then
  `Clipboard.SetText()`.
- `pastePassword()`: `Clipboard.Text()`, refuse empty or over 1 KiB, release
  held keys, `send({t:"type-secret", text})`, then drop the local copy. The text
  never goes into the DOM, a toast or `console`.
- The keydown handler sends ⌘V / ⌘C / ⌥⌘V to these instead of keeping them
  local, and only while in control.
- No Go changes: the ticket and token flow of 103 is unchanged.

### 4.3 Failure modes

| Case | Behaviour |
|---|---|
| Watch-only ticket or `GW_VIEW_ONLY` | buttons disabled; the gateway ignores clip messages |
| No reply to copy in 3 s (old gateway image without clipboard) | toast `This computer doesn't support copy yet` |
| Desktop app doesn't take Ctrl+V (terminal uses Ctrl+Shift+V) | text is still on the desktop clipboard; the toast says so |
| Socket drops mid-copy | the pending copy fails with a toast; reconnect as in 103 |
| Text over 256 KiB | refused on the sending side, with a toast |

## 5. Security and privacy

- Clipboard text can hold secrets in both directions. It moves only on an
  explicit button or ⌘C / ⌘V while in control, never in the background.
- It travels over the same authenticated, single-use-ticket WebSocket as
  input (tailnet plus TLS), and is gated like input: a watch-only ticket can't
  read or write the clipboard.
- The desktop is shared (007): text pasted there can be read by agents with
  `mcp-desktop` and by anyone else viewing it. The Paste button's title says
  "visible to agents on this computer".
- The gateway never logs clipboard text, only sizes.
- **Passwords** go through `type-secret` only: not the desktop clipboard, not
  logs, not toasts. But once typed, the password is in a page on a **shared**
  desktop: any agent with `mcp-desktop` can read the field's value through the
  browser tools (DOM / CDP), and Chromium may offer to save it in the profile
  on `/data`. Use it only for sites where that is acceptable, and prefer
  sign-ins that stay logged in (cookies) so you type rarely. Section 9 has the
  1Password route that keeps even that away.

## 6. Test plan

- desktop-gw unit tests: message parsing and gating (view-only rejects),
  size cap, SelectionRequest answering for each target (with a fake X
  connection where xgb allows, otherwise in the existing e2e under Xvfb).
- `e2e.sh`: paste `héllo привіт 🙂` into a text field in Chromium, read the
  field back over MCP; copy text selected by the agent, check the reply.
- screen.js in the harness: buttons disabled until control; ⌘V/⌘C/⌥⌘V routed;
  timeout toast against a gateway that doesn't answer; the secret never appears
  in the DOM, toasts or console.
- desktop-gw: `type-secret` with `Pa$$wörd-Ї🙂` into a password field, checked
  by submitting a test form; the log contains only the length; the CLIPBOARD
  owner is unchanged afterwards.
- Manual in the app: paste a URL into Chromium's address bar, copy a page's
  text back to the Mac, try Ukrainian text, check watch-only.

## 7. Rollout and rollback (live cluster, §7)

1. Build and test desktop-gw in `tmp/mcp-desktop-demo`.
2. Build the `localhost:5001/pi-bot/mcp-desktop` image on k3s and show the
   SandboxTemplate digest diff. **Needs your OK.** The template change reaches
   only new sandboxes: the proxy keeps the current `agent-computer` sandbox
   until its 24 h TTL is nearly over, then creates a fresh one. To switch at
   once, delete that sandbox (the next request creates one), which also drops
   its `/data` (Chromium profile, so sites sign out).
3. Ship screen.js with `make app`. An old gateway just times out copy (4.3).
4. Rollback: patch the SandboxTemplate back to the previous digest (kept in
   the diff); the app degrades to the timeout toast.

## 7a. Verification (2026-11-15)

- desktop-gw unit tests: `TestTypePlan`, `TestCheckText`, `TestHandleClipRepliesAndNeverEchoesSecrets`, `TestSpareKeycodeAndRunes`.
- Real desktop: the `cua-clip` image in a throwaway container on k3s (not the
  cluster), Chromium with one text field, driven over `/ws/screen` by a test
  client. Paste then Select all + Copy returned `héllo привіт 🙂 & <tag> "q"`
  intact; type-secret then Copy returned `Pa$$wörd-Ї🙂_Z9` (Ї and 🙂 typed via
  a remapped spare key); the type-secret reply had only the length; the log
  had only byte counts.
- screen.js in the harness: buttons disabled until control and again after
  release; Paste, Copy, 🔑, ⌘C and ⌥⌘V routed; toasts show counts only; the
  secret is never in the DOM; an empty Mac clipboard says so.
- Rollout, approved by the user: SandboxTemplate `mcp-desktop` patched to
  `sha256:bfd77e53…` (Ready, generation 14 observed); the running sandbox keeps
  the old image until the proxy replaces it near its 24 h TTL (user's choice,
  so the agent using it isn't interrupted and logins are kept until then).
- Pending: the app against the deployed computer, once it runs the new image.

## 8. Decisions (user, 2026-11-15)

1. Paste presses Ctrl+V itself. In a terminal that wants Ctrl+Shift+V the text
   is still on the desktop clipboard.
2. ⌘C, ⌘V and ⌥⌘V do Copy, Paste and Paste password while in control; other ⌘
   shortcuts stay with PiBot.
3. Paste password doesn't press Enter.
4. CLIPBOARD only; PRIMARY is not synced.

## 9. Research: 1Password and computer-use agents (2026-11-15)

What 1Password offers, from its own pages (inferred where noted):

- **1Password for Agents** (support.1password.com, Nov 2026): opt-in, for
  personal agents. "The agent can only request that 1Password prompt you to
  sign in". You approve in the 1Password app, and 1Password "fills your
  username, password, and one-time passwords directly into the website's
  sign-in form outside the agent's view, then submits the form". Supported
  agents are a fixed list (Claude Duet, Grok Bot, Instinct, Muse, Town), plus a
  waitlist. Individual and Families accounts on 1Password.com only; Login items
  in Personal/Private vaults; no passkeys, no shared vaults; an approval lasts
  up to 30 days.
- **Secure Agentic Autofill** (Browserbase integration, early access since
  Oct 2025): the 1Password extension runs inside the remote Chromium, paired to
  your 1Password device over an end-to-end encrypted channel (Noise
  protocol). Your backend, not the model, calls the extension's API over CDP
  (createAccessRequest, then fillCredential) and you approve on the desktop
  app. Registering the OAuth client needs a 1Password Business account and a
  production HTTPS redirect URL.
- **MCP**: 1Password says it won't hand credentials to models over MCP. Its
  Environments MCP server returns names, never values.
- **Service accounts / SDKs**: scoped tokens for automation, suited to
  API keys in pipelines, not to typing into web forms.

What it means here:

- Our agent computer is self-hosted Chromium, not a listed agent or
  Browserbase. Nothing on those pages says a self-hosted browser is supported.
  The Browserbase flow (extension in the remote Chromium, backend calls over
  CDP, approval on the Mac) looks technically reproducible on mcp-desktop,
  since cua-driver already drives that Chromium over CDP, but whether
  1Password permits it outside its partners is **not verified**, and it needs a
  Business account to register the client.
- Until then, Paste password in this spec is the manual route: you approve by
  copying from 1Password yourself, and the secret reaches only the field you
  focused. It doesn't protect the field from other agents on the shared
  desktop. 1Password's autofill doesn't either, because the value still ends up
  in the agent's page, but it submits at once.
- A later spec could add a fill path that never shows the secret to the
  viewer: PiBot reads a 1Password item with the 1Password CLI or SDK on the Mac
  after Touch ID, then sends it with `type-secret`. That needs a decision on
  installing the 1Password CLI.

Sources: [1Password for Agents](https://support.1password.com/1password-for-agents/),
[Closing the credential risk gap for browser-use AI agents](https://1password.com/blog/closing-the-credential-risk-gap-for-browser-use-ai-agents),
[Use 1Password with AI agents](https://www.1password.dev/security-for-ai),
[Browserbase: 1Password agentic autofill](https://docs.browserbase.com/integrations/1password/agentic-autofill),
[Where MCP fits and where it doesn't](https://blog.1password.com/where-mcp-fits-and-where-it-doesnt).
