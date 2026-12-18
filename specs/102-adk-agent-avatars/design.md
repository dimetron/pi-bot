# 102 ADK agent avatars: a shape and a colour per agent

Status: Implemented
Updated: 2026-11-15
Covers: [`cmd/pibot/frontend/`](../../cmd/pibot/frontend/), [`internal/mascot/`](../../internal/mascot/), [`internal/kagent/`](../../internal/kagent/), [`internal/desktop/`](../../internal/desktop/), [`internal/roster/`](../../internal/roster/), [`deploy/roster.yaml`](../../deploy/roster.yaml)
Builds on: [005](../005-desktop-service/design.md), [006](../006-desktop-app/design.md), [001](../001-roster-sync/design.md)

Implemented in commit 2170eea; the manual check in the rebuilt app (section 6) is still pending.

## 1. Context and problem

Every agent on the managed `kagent` runtime (Google ADK, icon `adk`) shows the
same Google ADK mark (006 §3, `kagent.HarnessIcon`). Twenty-two of the roster
agents run there, so the list is a column of identical icons and the avatar
says nothing about which agent it is. Grok gave each bot its own mascot: a
coloured shape with two eyes. The user wants that back for ADK agents.

## 2. Goals and non-goals

Goals:

- Each ADK agent shows a mascot avatar: one of a fixed set of **shapes**, filled
  with one of a fixed set of **colours**, with two dark eyes.
- The user picks the shape and colour from the app. The choice is stored in the
  cluster, so it is the same on every device and survives a reinstall.
- `deploy/roster.yaml` can set the initial avatar, like `group:`.
- An ADK agent with no choice gets a stable default, so the list is never
  uniform.

Non-goals:

- Agents on other harnesses (Claude Code, Codex, Pi, ...) keep their product
  mark. Agents with no known harness keep the letter tile.
- No grid view of agents (the screenshot's layout); the sidebar list stays.
- No custom images, uploads, free colour pickers or animation.
- No avatars in the tray menu (Wails menu items are text).

## 3. User-visible behaviour

**Where the mascot shows:** the agent list, the chat header, the agent panel
header and the Alerts list, which are the places that show the avatar today
(006 §3). The ready dot stays at the bottom right, as now.

**Shapes (10)**, drawn as original SVG paths in a 64x64 box:

| id | Shape |
|---|---|
| `round` | circle |
| `pill` | wide rounded capsule |
| `squircle` | rounded square, tilted 10° |
| `hex` | rounded hexagon |
| `triangle` | rounded triangle |
| `shield` | rounded pentagon, point down |
| `flower` | six round lobes |
| `star4` | four-point star with soft points |
| `splat` | seven-point soft star |
| `gourd` | round body with a small stem |

**Colours (8):** `teal`, `green`, `blue`, `purple`, `pink`, `red`, `orange`,
`brown`. Each is a CSS token with a light and a dark mode value. Eyes are two
slanted dark ovals placed by shape, so they sit on the body of every shape.

**Default:** with no stored choice, shape and colour come from a hash of the
agent slug (`namespace/name`), so the default never changes between launches or
devices. Two agents can share a default; the user resolves that by picking.

**Changing it:**

- Right-click an ADK agent: the context menu gets **Change avatar…** above
  "Move to group".
- Or click the big avatar in the agent panel header.
- Both open a popover: a row of the 10 shapes in the current colour, a row of 8
  colour swatches, a live preview, **Save**, **Reset to default** and **Cancel**.
  Esc or a click outside cancels.
- Save writes to the cluster and updates every avatar of that agent at once.
  Errors show as a toast, and the avatar keeps its previous look.
- Agents not labelled `app.kubernetes.io/part-of: pi-bot` show the menu item
  disabled, like "Move to group" (006 §3).

## 4. Design

### 4.1 Storage

- Label `pi-bot/avatar` on the **Agent**, value `<shape>.<colour>`, e.g.
  `flower.orange` (label values can't hold `/`; everywhere else the form is
  `<shape>/<colour>`, converted by `mascot.ToLabel` / `FromLabel`). No label, or
  a value with an unknown shape or colour, means "use the default".
- *Changed while building:* the design said annotation. kagent's `UpdateAgent`
  copies only `spec` and `labels` from the request
  (`core/internal/grpcserver/agent.go:88-89` in the pinned kagent module), so an
  annotation can be set at create but never changed. The first apply reported
  17 updates "done" with nothing stored; the second dry run showed the same 17.
- Only the Agent is written. The AgentTemplate is untouched, so a template
  change never triggers a new prepared revision.

### 4.2 kagent client (`internal/kagent`)

- `Agent` gains `Avatar string` (`json:"avatar,omitempty"`), read from the
  label next to the group label, and `Mascot string`
  (`json:"mascot,omitempty"`): for agents whose icon is `adk`, `Agents()` sets
  it to `mascot.Resolve(Avatar, namespace, name)`; for every other agent it is
  empty.
- `AvatarLabel = "pi-bot/avatar"`.
- `(*Client) SetAvatar(ctx, ref Ref, avatar string) error`: reads the Agent,
  refuses agents without the `part-of: pi-bot` label (same error as
  `SetGroup`), sets the label (or removes it for `""`), and updates with the
  read `resourceVersion`. A conflict returns the server error, and the UI shows
  it.

### 4.3 Desktop service (`internal/desktop`)

- `Service.SetAvatar(namespace, name, avatar string) error`: validates `avatar`
  with `mascot.Validate` (`""` is allowed), calls the client with the default
  30 s timeout, then emits `agents`, as `MoveAgent` does.
- `Service.AvatarOptions() mascot.Options` returns `{shapes: [...], colours: [...]}`
  so the frontend never hard-codes the lists.

### 4.3a Shared lists (`internal/mascot`)

*Changed while building:* the lists, `Validate`, `Default` and
`Resolve(stored, namespace, name)` live in a new package `internal/mascot`,
because the roster, the desktop service and the kagent client all need them.
Appending a shape or colour is safe; reordering or removing one changes every
default.

### 4.4 Roster (`internal/roster`, `deploy/roster.yaml`)

- New optional field `avatar: <shape>/<colour>`. `Validate` rejects unknown
  values with `<slug>: ` followed by the `mascot.Validate` message,
  `avatar "<v>" is not <shape>/<colour> (shapes: <list>; colours: <list>)`.
- `Validate` also refuses `avatar:` on adopted entries and on entries whose
  `harness:` is set to something other than `kagent`, where it would never show.
- Rendering adds the label to the Agent only when `avatar:` is set.
- Like `group:` (D5, 001 §4), it is only the initial value: once the Agent has
  the label, `pibot-sync` copies the cluster value into what it sends, so it is
  never drift and survives updates for other reasons (kagent replaces all
  labels on update). An agent without `avatar:` in the roster never gets the
  label from the sync.

### 4.5 Frontend (`cmd/pibot/frontend`)

- A new file `mascot.js` (ES module, embedded like the rest; no build step)
  exports `mascotSVG("<shape>/<colour>")`. It draws the 10 shapes in a 64x64
  box (rounded polygons are a filled polygon with a same-colour round-join
  stroke) and two slanted eye ellipses per shape. Colours are CSS classes
  `.m-<colour>` with light and dark values in `style.css`.
- `avatar(name, ready, icon, mascot)`: when the agent has a `mascot`, render it;
  otherwise the harness mark or letter tile as before.
- *Changed while building:* the default is computed only in Go and arrives as
  `mascot`, so the frontend has no hash. It is FNV-1a 32-bit over
  `namespace/name`: shape = h mod 10, colour = (h / 10) mod 8;
  `internal/mascot` `TestDefault` pins three values. The frontend contains no
  hash and no copy of these vectors.
- Popover follows the existing move-menu code (position, Esc, outside click).
  After Save the agent list reloads, and the open agent's header and panel are
  redrawn from the new object.

### 4.6 Failure modes

| Case | Result |
|---|---|
| Unknown label value (hand edit, older app) | default mascot, no error |
| Agent not part of pi-bot | menu item disabled; the service also refuses |
| Update conflict or network error | toast with the error, avatar unchanged |
| Harness changes from ADK to another | product mark wins; the label is kept and returns if it changes back |

## 5. Security and privacy

Display-only metadata. No Secrets, no new egress, no backup content. The SVGs
are inline and static; no user-supplied markup is rendered.

## 6. Test plan

- `internal/kagent`: `setLabel` sets and removes the label and refuses foreign
  agents (`TestSetLabelSetsRemovesAndRefusesForeign`).
- `internal/desktop`: `SetAvatar` rejects unknown values, stores and refreshes
  (`TestSetAvatarValidatesStoresAndRefreshes`).
- `internal/mascot`: the default-hash vectors are pinned in `TestDefault`, and
  the label conversion in `TestLabelRoundTrip`, in `internal/mascot/mascot_test.go`.
  The frontend has no hash, so there are no vectors to share with it.
- `internal/roster`: validation of `avatar:`; rendering adds the label;
  plan keeps a cluster value that differs from the roster (no update) and
  carries it through an update; the fake keeps annotations on update, like kagent.
- Manual (`make run`): every ADK agent shows a mascot; change one from the list
  menu and from the panel; it persists after restart; a Claude/Codex/Pi agent
  keeps its product mark; dark mode colours; a foreign agent has the item
  disabled.

## 7. Rollout and rollback

- App change plus a roster schema addition. Nothing changes in the cluster until
  the user saves an avatar or adds `avatar:` to the roster and runs
  `pibot-sync -apply` (dry run first, AGENTS.md §7).
- Rollback: revert the commit. Leftover `pi-bot/avatar` labels are
  harmless; remove them with `kubectl -n kagent label agent <name> pi-bot/avatar-`
  if wanted.
- Docs in the same change: AGENTS.md §8 (harness icons bullet), DESIGN.md new
  `D14` (why a label, why ADK only), ARCHITECTURE.md component table, and
  006 §3.

## 8. Open questions

Resolved at approval (2026-11-14, the proposals were accepted):

1. ADK agents with no choice get the hashed default mascot.
2. Mascots stay ADK-only; agents with no known harness keep the letter tile.
3. `deploy/roster.yaml` has initial `avatar:` values for the 17 non-adopted
   agents shown in the user's picture, matched by eye (inferred, edit freely).
   The adopted agents (`kagent-gh`, `pi-go-gh`, `agw-gh`) run on `pi-go`, not
   ADK, and validation refuses `avatar:` on adopted entries anyway.

Open:

4. Applied 2026-11-14 on the user's "finish implement adk avatars": 17
   label-only Agent updates; agents stayed Ready, generation unchanged; the next
   dry run is clean (0 updates).
5. Review #4 (a sync update drops hand-added annotations) does not hold:
   kagent never changes annotations on update. The opposite is true and is now
   an open question in 001: annotation changes in the roster (display name,
   reconstructed) are never applied and show as drift on every sync.
