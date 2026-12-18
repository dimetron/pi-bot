# 102: plan

Each step builds, vets and tests on its own (`CGO_ENABLED=1 go build ./... && go vet ./... && go test ./...`).

1. **`internal/mascot`.** Shape and colour lists, `Validate`, `Default`
   (FNV-1a over `namespace/name`), `Resolve`, `All`. Tests: `TestValidate`,
   `TestDefault` (pinned vectors), `TestResolve`. Done.
2. **kagent client.** `AvatarLabel`, `Agent.Avatar` and `Agent.Mascot`
   (resolved in `Agents()` for icon `adk`), `SetAvatar` with a shared
   `owned`/`setLabel` helper beside `relabel`. Test:
   `TestSetLabelSetsRemovesAndRefusesForeign`. Done.
3. **Desktop service.** `API.SetAvatar`, `Service.SetAvatar` (validate, call,
   emit `agents`), `Service.AvatarOptions`. Test:
   `TestSetAvatarValidatesStoresAndRefreshes`. Done.
4. **Roster.** `avatar:` field, validation (known value, not on adopted
   entries), Agent-only label (an annotation could not be updated, see design §4.1), sync keeps and carries the cluster value.
   Test: `TestAvatarValidateRenderAndKeepAppChoice`. Initial values for 17
   agents in `deploy/roster.yaml`. Done; applied 2026-11-14 as 17 label-only
   Agent updates; the next dry run is clean.
5. **Frontend.** `mascot.js`, `avatar()` with `mascot`, all four call sites,
   "Change avatar…" in the context menu, clickable panel avatar, the picker,
   CSS tokens for both modes. Visual check: all 80 combinations rendered in a
   browser (dark mode, 56 px and 30 px). Done.
6. **Docs.** AGENTS.md §8 and layout, DESIGN.md D14, ARCHITECTURE.md component
   row, pointers in specs 001, 002, 005, 006. Done.
7. **Verify in the app.** `make app`, open it, check the list, change an avatar
   from the menu and the panel, restart, check it persisted; Claude/Codex/Pi
   agents keep their marks; a foreign agent shows the item disabled. Pending.
