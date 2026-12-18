# 008 review

Reviewed 2026-11-14 against `deploy/*.yaml`, `docs/TOOLS.md`, `internal/roster/roster.go`, `deploy/roster.yaml` (structure only), AGENTS.md and `specs/007-agent-computer/design.md`. The cluster was not contacted and `backup/` was not read. Verified without finding a fault: all object kinds, names, namespaces and labels; the 44 origins of `coding-downloads-egress` and their grouping; the other four policies; the SandboxTemplate fields and image digest; both ModelConfigs; the nginx config, Deployment and Service fields; `TOOLS.md` counts (18 and 23/6/5/10/13/58/8/1/1/1 = 126); roster lines for `claude` and `codex`; the `DefaultSettings.Egress` map and egress rendering order; the links to 001 and 007; section order matches AGENTS.md §9.3; no em-dashes; no secret values.

| id | severity | claim | evidence | resolution |
|---|---|---|---|---|
| F1 | med | "Six files in `deploy/` (besides `roster.yaml`)" and "the six files" | `deploy/` holds five besides `roster.yaml`: egress, sandbox-skills, modelconfigs, claude-ollama-proxy, agent-computer-ingress | fixed in design.md (section 1 and goals) |
| F2 | med | Open question 6: the `authorization` vs `token` keys of `mcp-desktop-auth` are "unverified", and the section 4.1, 5 and 6 text points at it as a conflict | `deploy/egress.yaml:138`, `deploy/agent-computer-ingress.yaml:7`, `AGENTS.md:201`; the orchestrator recorded both keys exist | fixed in design.md (4.1, 4.8, 6 and question 6 now say both keys exist and a rebuild must recreate both; the Secret was not re-observed) |
| F3 | low | egress.yaml has "seven lines of header comment" | `deploy/egress.yaml:1-4` is four comment lines, then `---` | fixed in design.md |
| F4 | low | "the first comment line of each file shows the apply form" | Form is on `egress.yaml:4`, `sandbox-skills.yaml:9`, `claude-ollama-proxy.yaml:9-10`, `modelconfigs.yaml:2`; the Ingress has none | fixed in design.md |
| F5 | low | `kagent-api-egress` at `egress.yaml:112`, `mcp-desktop-egress` at `:128` | `deploy/egress.yaml:111` and `:127` | fixed in design.md |
| F6 | low | `knownTool` at `roster.go:71-72` | `internal/roster/roster.go:73` | fixed in design.md |
| F7 | med | Question 10: links to 007 "point to a future path" because 007 does not exist; also cites `TOOLS.md:28`, which is only the ARCHITECTURE pointer | `specs/007-agent-computer/design.md` exists and the links resolve; the AGENTS.md references are `docs/TOOLS.md:256-257`, and AGENTS.md:195 and :201 do hold the grant flag and token command, so there is no discrepancy | fixed in design.md (question removed; it was stale and not a real disagreement) |
| F8 | low | Question 9 mixes the missing Ingress apply comment with the missing NetworkPolicy | The NetworkPolicy gap is already in section 6 ("Proxy hardening") | fixed in design.md (question 9 now covers only the Ingress header) |
| F9 | low | Question 5: `mcp-desktop` "listed twice in one paragraph" at `TOOLS.md:259-262` | It appears in two paragraphs, `TOOLS.md:253-257` and `:259-262` | left for author: wording nit, the substantive contradiction (`:262` vs `:254`) is correct |
| F10 | low | Questions 3 and 4 both report stale policy lists in AGENTS.md and ARCHITECTURE.md | `AGENTS.md:72,179,190`, `docs/ARCHITECTURE.md:223-226` | left for author: separate defects (description vs list), though they could be merged. Question 2 (43 vs 44) also belongs to the same doc-drift group |
| F11 | low | Spec is not listed in `specs/README.md` | `specs/README.md` has no 007 or 008 row | left for author: outside the permitted edit scope (design.md only) |
| F12 | low | Line refs `roster.go:226-244` and `roster.go:68` | The egress loops are in `AgentObject` (`roster.go:222-`); `:68` is correct | left for author: range is close enough, no wrong claim |

Open questions check: 1 (`egress.yaml` has no `github-egress` or `linear-egress`, `roster.go:68`, `sandbox-skills.yaml:32`) real; 2 (44 origins vs `AGENTS.md:190` "43") real; 3, 4, 5 real; 6 resolved; 7 real (`AGENTS.md:178-183`); 8 real (`claude-ollama-proxy.yaml:75`); 9 real. Question 1 duplicates `specs/001-roster-sync/design.md:353` by design and says so.

Counts: high 0, med 3 fixed (F1, F2, F7), low 9 (5 fixed, 4 left: F9, F10, F11, F12; F3-F6 and F8 fixed).
