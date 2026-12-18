# 117 · Light / Dark theme setting: plan

1. `internal/settings`: `Theme` field, `ThemeOf`, constants. Test `TestThemeOf`.
2. `internal/desktop/theme.go`: `Theme`, `SetTheme` (validates, saves, emits `theme`). Test `TestSetTheme`.
3. `style.css`: dark media blocks → `[data-theme="dark"]` rules; opaque body for a forced theme.
4. `frontend/theme.js`: apply, follow the OS on System, listen to `theme`; imported by `app.js` and `settings.js`; Mermaid uses `isDark()`.
5. Settings → Appearance segmented control.
6. `cmd/pibot/main.go`: native window appearance from the saved theme.
7. Verify: `make test`, browser preview, manual check in the rebuilt app. Docs: spec as-built, README, AGENTS.md §8.
