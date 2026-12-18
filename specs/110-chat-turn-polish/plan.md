# 110 plan

1. Tool groups: timed live summary, `closeGroup`, name tally, the turn ticker. Verify: a tool-using turn in the app.
2. Tool states: `setToolState` with stopped, waiting, allowed and denied; `endTurn` stops running calls. Verify: Stop mid-tool.
3. Thinking: live open block, `finishThought`. Verify: a pi-go turn.
4. Follow-scroll: `follow`, `nextFollow`, listeners; `flushPatches` and the chat handler scroll only while following. Verify: scroll up mid-stream.
5. Composer: `startTurn`/`sendText` (failed send restores text), queue, IME 229, slash menu (`index.html` listbox). Verify: queue, `/sch`, Send with the tunnel down.
6. Empty chat intro. Verify: New chat.
7. CSS: shimmer, pulse, reduced motion, queue, slash, intro. Verify: light and dark, reduced motion.
8. Docs: AGENTS.md §8, specs/README.md.
