# 100: plan

Each step builds, vets and tests on its own.

1. **Service.** `Cron` and `Prompt` on `desktop.Upcoming`, filled in
   `AgentPanel`; `TestAgentPanel` asserts them. Done.
2. **Schedules tab.** Third panel tab with a count badge, remembered in
   `pibot.panelTab`. `renderSchedules`: Upcoming (expandable row: cron · time
   zone, prompt clamped to 6 lines with "Show all", Run now → `RunNow` then
   reload) and Recent runs. `renderActivity` keeps only Computer. Done.
3. **Remove the sidebar Schedules view.** Tab, `#view-schedules`,
   `loadSchedules`, `scheduleCard`, `loadRuns`, the refresh handler, the
   `showView` branch and unused CSS (`.card` and `.pill` stay for Alerts). Done.
4. **Tray.** Schedules item removed from `cmd/pibot/main.go`. Done.
5. **Docs.** AGENTS.md §8, DESIGN.md D12 table and §3, ARCHITECTURE.md,
   pointers in 005 and 006, `specs/README.md`. Done.
6. **Verify.** `go vet ./... && go test ./...` and `make app` pass. Manual check
   in the rebuilt app is pending: the user's running PiBot is an older build and
   was not restarted, so a chat in progress isn't cut off.
