# 115 Background chats: plan

Updated: 2026-11-16. Branch `feat/115-background-chats` in `.worktrees/115-background-chats`.

1. `internal/kagent`: `Subscribe`, `Transcript` / `Running`. Tests. ✅
2. `internal/desktop`:
   - the reconnect loop (`runTask` / `pump`), `retryable`, `Attach`, `Detach`, `DetachAll`, `Running`;
   - the transcript and agent caches;
   - `DetachAll` and cache clearing on a server switch.
   - Tests under `-race`. ✅
3. Frontend:
   - turns by chat, routing events by message id, background ends, `showTurn`, attach on open, queues by chat;
   - markers, the info toast, no cancel on a switch. ✅
4. Browser preview with a stub runtime: parallel replies, attach, toast. ✅
5. Docs: AGENTS.md §8, ARCHITECTURE.md, README. ✅
6. Manual check in the real app, for the user:
   - a long pi-go reply while switching agents;
   - Wi-Fi off for 10 s mid-reply;
   - quit and relaunch mid-reply. ⏳
