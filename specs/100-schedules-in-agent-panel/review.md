# 100 review

Fresh-eyes review, 2026-11-15, after the code landed.

| # | Severity | Finding | Resolution |
|---|---|---|---|
| R1 | low | After the on/off switch resumes a schedule, its next run stays empty until the panel reloads. | Fixed: the toggle reloads the panel data after `SetPaused`. |
| R2 | — | 005, 006, ARCHITECTURE.md and DESIGN.md still described the sidebar Schedules view and the tray item. | Fixed. |
| R3 | — | No `design.md`: `brief.md` carries the status and acts as the spec, which §9.2 allows for small changes. | Accepted. |
