# 117 · Light / Dark theme setting

Status: Implemented
Updated: 2026-11-16
Code: `cmd/pibot/frontend/style.css`, `cmd/pibot/frontend/theme.js` (new), `app.js`, `settings.html`/`settings.js`, `internal/settings`, `internal/desktop/settings.go`, `cmd/pibot/main.go`

## 1. Context and problem

PiBot follows the OS appearance only (`@media (prefers-color-scheme: dark)` in five places in `style.css`, one `matchMedia` check for Mermaid). There is no way to keep the app light on a dark Mac or the other way round. User request, 2026-11-16: "add settings Light / Dark theme".

## 2. Goals and non-goals

Goals:
- Settings → **Appearance** with three choices: **System** (default, today's behaviour), **Light**, **Dark**.
- The choice applies at once to every open window (main, Settings), and is kept across restarts.

Non-goals: custom colours or accent picker; per-profile themes; theming the agent computer's screen stream (it shows a remote desktop as-is).

## 3. User-visible behaviour

- Settings gets an "Appearance" section at the top: a three-way segmented control `System · Light · Dark`. Changing it saves immediately (no Save button), like the profile selector.
- Light / Dark override the OS. System follows it live, as now.
- Mermaid diagrams already drawn keep their colours until the chat is reopened; new ones use the current theme.
- macOS window chrome (title-bar area, traffic lights, translucent sidebar backdrop): with Light or Dark the app paints an opaque background so the backdrop never shows the wrong appearance; the native window appearance is set from the saved theme at launch. Inferred from Wails v3.1.0's API (window `Appearance` is a create-time option only): after switching, the traffic-light area matches only after a restart. The settings hint says so.

## 4. Design

- **Storage:** `settings.Settings.Theme string` (`json:"theme,omitempty"`): `""`/`"system"`, `"light"`, `"dark"`; anything else reads as system. Global, not per profile (like the agent computer fields).
- **API:** `SettingsView.Theme`; `Service.SetTheme(theme string) error` validates, saves, emits `"theme"` with the value. `Service.Theme() string` for windows on load.
- **CSS:** each dark block becomes attribute-scoped: `:root[data-theme="dark"] { …vars… }` and `[data-theme="dark"] .x { … }`. No `prefers-color-scheme` media queries remain in `style.css`. `color-scheme` follows the attribute so form controls and scrollbars match.
- **`theme.js`** (new, imported first by `app.js` and `settings.js`): `applyTheme(pref)` sets `document.documentElement.dataset.theme` to `light`/`dark` (System resolves through `matchMedia` and listens for OS changes) and `dataset.themeForced` when not System; `isDark()` for Mermaid. On load it calls `Theme()`, and it listens to the `"theme"` event.
- **Opaque background:** `:root[data-theme-forced] body { background: var(--bg); }` (as `.non-mac` does today).
- **Launch:** `cmd/pibot/main.go` reads the saved theme and sets `Mac.Appearance` to `NSAppearanceNameAqua` / `NSAppearanceNameDarkAqua` (unset for System) on the main and settings windows, and `Windows.Theme` Light / Dark / SystemDefault.
- **First paint:** until `Theme()` answers, the System resolution applies, so a forced theme may flash once at startup. Acceptable; noted.

## 5. Security and privacy

None: a UI preference in the existing 0600 settings file.

## 6. Test plan

- `internal/settings`: round-trip of `theme`; unknown value reads as system.
- `internal/desktop`: `SetTheme` saves, emits `theme`, rejects `"blue"`.
- Browser preview with the stub runtime: System/Light/Dark switch the variables (`--bg`) and the mascot/harness/dashboard overrides; OS change via emulation affects only System.
- Manual in the rebuilt app: switch in Settings, main window follows at once; restart keeps it.

## 7. Rollout and rollback

App-only. Rollback: revert; a stored `theme` field is ignored by older builds.

## 8. As built (2026-11-16)

- As designed. The five dark blocks in `style.css` became `[data-theme="dark"]` rules (`:root[data-theme="dark"]` for the variables, with `color-scheme: dark`).
- Mermaid is initialized before each render with the current theme, so a newly drawn diagram matches a changed theme.
- `Theme()` is also read when the Settings window is first created, so its native appearance matches.
- Checked in the browser preview with a stub runtime on a dark OS: System showed dark, Light and Dark overrode it (opaque `--bg` body), the Settings control showed the active choice, and a change made through `SetTheme` switched the main window live. Manual check in the rebuilt app pending.

## 9. Open questions

- Also a quick toggle in the tray or sidebar footer? Proposed: Settings only, as asked.
