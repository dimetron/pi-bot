Status: Implemented
Updated: 2026-11-15
Covers: `cmd/pibot/frontend/` (`index.html`, `app.js`, `style.css`), `cmd/pibot/main.go` (tray), `internal/desktop/panel.go`

Implemented in commit 2170eea; the manual check in the rebuilt app is still pending. The as-built behaviour is in [006](../006-desktop-app/design.md) section 3.13 and [005](../005-desktop-service/design.md) section 4.6.

# 100: Schedules move into the agent panel

## Problem

The desktop app shows schedules in two places:

- The sidebar's **Schedules** tab: cards grouped by agent with cron, time zone,
  next run, paused state, prompt, pause/resume, run now, and per-schedule recent runs.
- The agent panel's **Activity** tab (D12): *Recent runs* (all of the agent's
  schedules merged) and *Upcoming* (cron in words, next run, on/off switch),
  above the Computer section.

The two overlap. To act on an agent's schedule you leave the agent, find it in a
global list, and come back. Each schedule belongs to exactly one agent, so the
agent panel is the natural home. The user also asked (2026-11-14) to take
*Recent runs* and *Upcoming* out of Activity into a separate Schedules section
per agent, so Activity is about the agent's runtime only.

## Goals

- The agent panel gets a third tab, **Schedules** (Activity · Schedules ·
  Library). It is the one place to see and manage an agent's schedules:
  everything the sidebar Schedules tab offers today.
- Activity keeps only the Computer section (chat actor, agent computer card,
  runtime/model/tools/status/revision, instructions).
- The sidebar has two tabs: Agents and Alerts.

## Non-goals

- No change to schedule semantics, `pibot-sync`, the watcher, alerts or notifications.
- No create, edit or delete of schedules from the app (still `deploy/roster.yaml` + `pibot-sync`, D5).
- No cross-agent "all schedules" overview. Alerts still list every finished run.

## Behaviour

**Schedules tab**, in this order:

1. *Upcoming*: one row per schedule, as today (clock, name, "Weekdays at 11:00
   (Europe/Prague) · next …", on/off switch). Clicking a row expands it in
   place, one at a time:
   - the raw cron expression and time zone, e.g. `0 8 * * 1-5 · Europe/Prague`;
   - the prompt, clamped to 6 lines with "Show all";
   - a **Run now** button. After a trigger the tab reloads its runs, so the new
     run appears under *Recent runs* and its row opens the session.
2. *Recent runs*: unchanged: merged across the agent's schedules, newest first,
   each opening its session.

Empty states: "No schedules." and "No scheduled runs yet.", as today.
The tab label shows the schedule count when there is at least one ("Schedules 3").
The tab choice is remembered (`pibot.panelTab`).

Removed:

- *Recent runs* and *Upcoming* from the Activity tab;
- the sidebar **Schedules** tab and `#view-schedules`;
- the tray's **Schedules** item. Pinned agents and "All agents" already open an
  agent, and its panel holds the schedules.

## Design

- `desktop.Upcoming` gains `Cron` and `Prompt` (both from `kagent.Schedule`, already
  fetched by `AgentPanel`). No new kagent calls.
- Frontend: `renderActivity` keeps the Computer section; a new `renderSchedules`
  builds the two sections from the same `AgentPanel` data. Expanded row id is
  kept in `panel` state across re-renders. Run now calls the existing `RunNow`
  binding, then reloads the panel data. `SetPaused` stays as is.
- Delete `loadSchedules`, `scheduleCard`, `loadRuns`, their CSS, and the
  `showView("schedules")` branch. `revealAgent` stays (tray, notifications, alerts).
- `Service.Schedules` and `Service.Executions` lose their only frontend callers.
  They are kept: `pibot-probe` and the tests use the client methods.
- A trigger failure shows the existing toast. The switch keeps its rollback on error.

Docs updated in the same change: `docs/DESIGN.md` D12 table and §3 Layout/Sidebar/Schedules/Tray,
`docs/ARCHITECTURE.md` component table, AGENTS.md §8 bullets, specs 005 and 006 pointers.

## Security and privacy

None new. Prompts were already shown in the Schedules tab. No Secrets touched.

## Test plan

- `internal/desktop/panel_test.go`: `AgentPanel` returns `cron` and `prompt` for each upcoming item.
- `go build ./... && go vet ./... && go test ./...`.
- Manual in `make app`: open chief-of-staff's panel, Schedules tab: expand a
  schedule, see cron and prompt, pause/resume; Activity shows no runs or
  schedules; no sidebar Schedules tab or tray item. Run now is not exercised on
  a live schedule without the user's OK (it really runs the agent).

## Rollout and rollback

App-only change, nothing in the cluster changes. Roll back by reverting the commit.

## Open questions

Resolved 2026-11-14: the user's instruction to move the sections into a
separate Schedules section per agent is taken as approval; the two open points
use the proposals (tray item removed; the Go bindings kept).
