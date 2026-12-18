# 102: code review (2026-11-14)

A fresh reviewer read the changed code against design.md. Nothing serious. No
nil-map writes in `owned`/`relabel`/`reannotate`; sync converges in every
roster/cluster combination (no repeating "annotations changed"); `.avatar-picker`
selectors beat the `.menu button` rules; SVGs are built with `createElementNS`.

| # | Severity | Finding | Resolution |
|---|---|---|---|
| 1 | low | Picker rebuilt its buttons on every pick, so keyboard focus fell to `<body>`; focus never entered the dialog; the panel avatar was click-only. | Fixed: buttons are built once and updated in place; the current shape gets focus on open; focus returns to the panel avatar on close; the panel avatar is `role="button"`, `tabindex="0"`, Enter/Space, with a focus ring. Arrow-key roving inside the radio groups is not done (Tab moves between buttons). |
| 2 | low | `openAvatarPicker` awaited `AvatarOptions` after `closeMenu()`, so a menu opened during the wait stayed behind. | Fixed: `closeMenu()` again after the await. |
| 3 | low | Saving reloaded the agent list with new objects, so the panel refetched Activity and Library and lost its toggles. | Fixed: `saveAvatar` hands the panel the fresh object before redrawing. |
| 4 | low | A sync update replaces the whole Agent; only the avatar (and the group label) are carried, so other cluster-only annotations are dropped. | Withdrawn after the apply: kagent never changes annotations on update (only spec and labels), so nothing is dropped. The reverse problem is recorded in 001. |
| 5 | low | `avatar:` accepted on entries with a non-ADK `harness:`, writing an annotation that is never shown. | Fixed: validation refuses it (`avatar is shown only for agents on the kagent (ADK) harness`). design.md §4.4 updated. |
| 6 | low | Test gaps: `reannotate` on an Agent with no annotations; template untouched by `SetAvatar`; `Mascot` empty for non-ADK. | Covered by `TestSetLabelSetsRemovesAndRefusesForeign` after the switch to a label; the roster test already asserts the template has no avatar. `SetAvatar` never calls `PutTemplate` (read in code). `Mascot` for non-ADK remains untested. |
