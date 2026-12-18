# 001 Roster sync: `internal/roster`, `cmd/pibot-sync`, `deploy/roster.yaml`

Status: Implemented
Updated: 2026-11-15
Covers:
- [`../../internal/roster/`](../../internal/roster/) (`roster.go`, `sync.go`, tests)
- [`../../cmd/pibot-sync/`](../../cmd/pibot-sync/main.go)
- [`../../deploy/roster.yaml`](../../deploy/roster.yaml) (format only; content is not described here)

This is an as-built spec. It describes what the code does on 2026-11-14. Where docs disagree with the code, the code is documented and the disagreement is listed in section 9.

Extended by [102](../102-adk-agent-avatars/design.md): optional `avatar:` field, validated by `internal/mascot`, rendered as the `pi-bot/avatar` label (`shape.colour`) on the Agent only, and, like `group:`, an initial value that sync keeps and carries through updates.

## 1. Context and problem

The agent team is recreated on a kagent cluster from the Grok Bot backup (AGENTS.md §1, §2). The team has two kinds of objects:

- **Agents**: each is an `AgentTemplate` plus an `Agent` (CRs in `api.kagent.dev/v1alpha3`).
- **Schedules**: kagent `ScheduledRun` rows. They are **not CRDs**; they exist only behind the gRPC service `kagent.api.v1.ScheduledRunService` (AGENTS.md §4, [D5](../../docs/DESIGN.md)).

`kubectl apply` covers the first kind but not the second. The roster is a single YAML file in git that defines both, and `pibot-sync` is a CLI that reconciles it with the cluster through the kagent API (the same gRPC-Web client the desktop app uses). The tool must be safe on a live, shared cluster: dry run by default, no deletes, no edits to objects it does not own, and no undoing of changes the user makes in the app (pausing a schedule, moving an agent to another sidebar group).

## 2. Goals and non-goals

Goals:

- Load and validate `deploy/roster.yaml`.
- Render each non-adopted agent into an `AgentTemplate` and an `Agent` object.
- Compute a plan (create, update, unchanged, skip) against the live cluster, and optionally apply it.
- Be idempotent: a second run after a successful apply plans only `unchanged` and `skip`.
- Keep the logic testable without a cluster, through an interface (`API`) that tests fake.

Non-goals (none of these exist in the code):

- Deleting or pruning anything. No `-prune` flag exists.
- Managing `Harness`, `ModelConfig`, `RemoteMCPServer`, `EgressPolicy` or `Secret` objects. The roster only references them by name.
- Managing schedule execution timeout. The sync neither sets nor changes it.
- Updating adopted agents. They are skipped entirely.
- Reading `backup/`. The roster is a derived file; the tool never opens the backup.
- Server-side validation of tool names, harness names, ModelConfig names or egress policy names against the cluster. Validation is local and static.

## 3. User-visible behaviour

### 3.1 Command line

`pibot-sync [flags]`, flags from the stdlib `flag` package:

| Flag | Default | Meaning |
|---|---|---|
| `-roster` | `deploy/roster.yaml` | Roster file path (relative to the current directory). |
| `-url` | `kagent.DefaultURL` (`http://kagent-api.localhost:8080`) | kagent UI origin. gRPC-Web is called under `<url>/api`. All trailing `/` characters are trimmed. |
| `-only` | empty (all agents) | Comma-separated agent slugs. Whitespace around items is trimmed and empty items are ignored. |
| `-apply` | `false` | Apply the plan. Without it the tool is a dry run. |

Environment: `KAGENT_TOKEN`, if set and non-empty, is sent on every request as `Authorization: Bearer <token>`. It is optional. There are no other inputs; the Settings file used by the desktop app is not read.

The whole run (plan and apply together) has a single context timeout of 5 minutes. The HTTP client itself has no per-call timeout (`http.Client.Timeout` is 0), so the context is the only deadline. Roster loading happens before the context starts. Flag parsing uses the `flag` default (`ExitOnError`): an unknown flag prints usage and exits 2, and `-h` exits 0.

### 3.2 Output

Output goes to stdout:

1. One line per planned action, in plan order. Format: kind padded on the right with spaces to 9 characters (`%-9s`), a space, the object label, then ` (reason)` only when a reason is present. Examples of the shape (not literal data): `create    AgentTemplate kagent/<slug>`, `skip      Agent kagent/<name> (adopted, not managed here)`, `update    Schedule kagent/<agent> "<name>" (cron, timezone or prompt changed)`.
2. A blank line, then `plan: N create, N update, N unchanged, N skip`.
3. Without `-apply`: `dry run: re-run with -apply to make these changes`, and the tool returns.
4. With `-apply`: for each create/update action, in plan order, either `done      <action line>` or `FAILED    <object label>: <error>`. `unchanged` and `skip` actions are not printed again.

Object labels are `AgentTemplate <ns>/<name>`, `Agent <ns>/<name>` and `Schedule <ns>/<agent> "<schedule name>"`. The reason text for a schedule create is `<cron> <timeZone>, paused, reconstructed` when the roster entry has `paused: true`, and `<cron> <timeZone>, active` otherwise. (The word "reconstructed" is printed for every paused schedule, whatever its `reconstructed` field says.)

### 3.3 Exit codes

The tool uses `log.Fatal`, so every runtime failure is exit code 1 with the message on stderr (a bad command-line flag is the exception, see 3.1). Success is 0.

| Condition | Result |
|---|---|
| Roster file unreadable, YAML invalid, or validation fails | Exit 1, nothing contacted. |
| Planning fails (listing schedules, or reading any object, errors) | Exit 1, nothing applied, no partial plan printed. |
| Apply: one or more actions fail | All remaining actions still run; after the last, exit 1 with `N actions failed`. |
| Dry run, with any plan | Exit 0, including when the plan has creates or updates. |

## 4. Design

### 4.1 Roster file format (`deploy/roster.yaml`)

YAML, UTF-8, parsed with `gopkg.in/yaml.v3`. Parsing is not strict: unknown keys are ignored and a missing key takes the Go zero value (a duplicate key in one YAML mapping is still a `yaml.v3` error). An empty file, or one without `agents`, loads as zero agents and is valid. Comments are free. The top level is one key:

```yaml
agents:            # list; order is the plan order
  - slug: ...
```

**Agent fields**

| Key | Type | Default | Meaning |
|---|---|---|---|
| `slug` | string | none (required, see validation) | DNS-1123 name. Becomes `metadata.name` of the template and agent. |
| `displayName` | string | `""` | Written to annotation `pi-bot/display-name`. |
| `grokId` | string | `""` | Written to annotation `pi-bot/grok-id`. |
| `pinned` | bool | `false` | When true, label `pi-bot/pinned: "true"` is set. When false the label is absent. |
| `group` | string | `""` | Sidebar group; becomes label `pi-bot/group`. Initial value only (4.6). Not allowed with `adopt`. |
| `harness` | string | `""` (use settings default `kagent`) | Overrides the Harness name. One of `kagent`, `claude`, `codex`. |
| `modelConfig` | string | `""` (use settings default `default-model-config`) | Overrides the ModelConfig name. Not checked against the cluster or a list. |
| `egress` | list of string | empty | Extra `EgressPolicy` names added to the agent beyond those implied by tools. Each must be DNS-1123. The policies themselves live in [`deploy/egress.yaml`](../../deploy/egress.yaml) and are applied with `kubectl`, not by this tool. |
| `adopt` | string | `""` | Name of an existing cluster agent this entry maps to instead of creating one. See 4.7. |
| `description` | string | `""` | `AgentTemplate.spec.description`. |
| `reconstructed` | bool | `false` | Written as annotation `pi-bot/reconstructed` (`"true"`/`"false"`). Marks inferred content (AGENTS.md §2). It has no behavioural effect. |
| `tools` | list of string | empty | RemoteMCPServer names. Must be in the known-tool set (4.2). |
| `systemPrompt` | string | `""` | `AgentTemplate.spec.systemPrompt`. Required unless `adopt` is set. |
| `schedules` | list of Schedule | empty | See below. |

**Schedule fields**

| Key | Type | Default | Meaning |
|---|---|---|---|
| `name` | string | none | Identifier unique within the agent. Used for duplicate checks and in the create request id. |
| `displayName` | string | `""` | When non-empty, it is the kagent schedule name and the sync key; otherwise `name` is. |
| `cron` | string | none | 5-field cron. |
| `timeZone` | string | none (required) | IANA time zone name. Not checked for validity locally. |
| `paused` | bool | `false` | Initial paused state on create only. |
| `reconstructed` | bool | `false` | Informational only; not rendered or used by the sync. |
| `prompt` | string | none | Prompt text sent on each run. |

The `prompt` and `systemPrompt` fields hold agent prompt text. They are personal-derived content (AGENTS.md §2); this spec does not reproduce any of it.

### 4.2 Types and settings

`Roster{Agents []Agent}`, `Agent`, `Schedule` mirror the tables above. `Settings` carries the cluster objects every rendered agent points at:

| Setting | Default (`DefaultSettings`) |
|---|---|
| `Namespace` | `kagent` |
| `ModelConfig` | `default-model-config` |
| `Harness` | `kagent` |
| `Egress` (RemoteMCPServer name to EgressPolicy name) | `github-mcp` to `github-egress`, `linear-mcp` to `linear-egress` |

`pibot-sync` always passes `DefaultSettings`; none of these is configurable from the CLI. All agents land in namespace `kagent` (see [D9](../../docs/DESIGN.md)).

Static sets used in validation:

- Known tools: `tavily-mcp`, `exa-mcp`, `github-mcp`, `linear-mcp`, `kagent-api`, `mcp-desktop`.
- Known harnesses: `kagent`, `claude`, `codex`.
- Name pattern DNS-1123: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`, and for slugs and groups also length at most 63.
- Prompt limit: 32768 bytes (`32 << 10`), the kagent server limit.

### 4.3 Validation (`Load`, `Validate`)

`Load` reads the file (error is returned as is), unmarshals (error wrapped as `<path>: <err>`), then validates. On a validation failure `Load` returns both the roster and the error; `pibot-sync` treats any error as fatal.

`Validate` does not stop at the first problem. It collects one message per violation, each prefixed `<slug>: `, and returns a single error `roster invalid:` followed by the messages, one per line, indented by two spaces. Rules, per agent in file order:

1. Slug must match DNS-1123 and be at most 63 bytes. Message: `slug is not DNS-1123`.
2. Slug must be unique across the roster. Message: `duplicate slug` (reported on the second occurrence).
3. If `adopt` is empty, `systemPrompt` must be non-blank (after trimming whitespace). Message: `systemPrompt is empty`.
4. If `group` is non-empty it must be DNS-1123, at most 63 bytes, and `adopt` must be empty. Message: `group must be a DNS-1123 label and is not applied to adopted agents`.
5. Each tool must be in the known-tool set. Message: `unknown tool "<t>"`.
6. If `harness` is non-empty it must be a known harness. Message: `unknown harness "<h>"`.
7. Each `egress` entry must be DNS-1123. Message: `egress policy "<e>" is not a DNS-1123 name`. (The length limit is not applied to egress names.)
8. Per schedule:
   - `name` unique within the agent: `duplicate schedule "<name>"`. Only `name` is compared, not `displayName`.
   - Cron valid (4.4): `schedule "<name>": <reason>`.
   - Prompt non-blank and at most 32768 bytes: `schedule "<name>": prompt must be 1..32768 bytes`.
   - `timeZone` non-empty: `schedule "<name>": timeZone is required`.

Not validated: `modelConfig`, `displayName`, `grokId`, uniqueness of schedule `displayName` values, whether `adopt` names a real agent, two entries adopting the same agent, whether a schedule's `name`/`displayName` is empty, and time zone correctness.

### 4.4 Cron validation

The expression is split on whitespace. It must have exactly 5 fields, else `cron "<expr>" must have 5 fields`. A field starting with `@` fails with `cron macros are not supported`. Each field is then split on `,`, `-` and `/`, dropping empty pieces; every remaining piece must be `*` or parse with Go `strconv.Atoi` (so `+5` passes), else `cron field "<f>" is not numeric`. A field made only of separators (for example `-`) has no pieces and passes. This rejects names such as `MON` or `JAN` and the characters `?`, `L`, `W`, `#`. It does not check value ranges, step or range semantics (for example `99 * * * *` and `5-1 * * * *` pass). Server-side validation by kagent is the final check.

### 4.5 CR rendering

Objects are plain `map[string]any` (`kagent.Object`) with `apiVersion: api.kagent.dev/v1alpha3`.

**Shared metadata** (identical on template and agent):

- `name`: slug; `namespace`: `Settings.Namespace`.
- Labels: always `app.kubernetes.io/part-of: pi-bot`. Plus `pi-bot/pinned: "true"` only when `pinned`. Plus `pi-bot/group: <group>` only when `group` is non-empty.
- Annotations, always all three: `pi-bot/display-name`, `pi-bot/grok-id`, `pi-bot/reconstructed`.

**AgentTemplate** `spec`:

- `description`: as in roster.
- `modelConfig: {name: <agent.modelConfig or settings.ModelConfig>}`.
- `systemPrompt`: as in roster, unmodified.
- `tools`: list in roster order, each `{mcp: {server: {kind: RemoteMCPServer, name: <tool>}}}`. An agent without tools gets an empty list, not an absent key.

**Agent** `spec`:

- `harnessRef: {name: <agent.harness or settings.Harness>}`.
- `template: {ref: {name: <slug>}}`.
- `egressPolicyRefs`: always present since 2026-11-15, an empty list when there is no policy, so dropping the last policy from the roster is drift (`TestPlanRevokesDroppedEgressAndPin`). Order: first, for each tool in order, its mapped policy from `Settings.Egress` (tools with no mapping contribute nothing); then each roster `egress` entry in order. Duplicates are dropped, keeping the first occurrence. Each item is `{name: <policy>}`.

No `skills`, `plugins`, `systemPromptFrom`, `harness` runtime fields or sub-agent tools are rendered.

### 4.6 Plan algorithm (`Plan`)

Inputs: an `API` implementation, the roster, `Settings`, and an optional slug filter. The `API` interface has seven methods: `GetAgentObject`, `GetTemplateObject`, `PutAgent`, `PutTemplate`, `Schedules`, `CreateSchedule`, `UpdateSchedule`.

1. Call `Schedules` once. An error aborts planning (`list schedules: <err>`). Index the result by (agent ref including namespace, schedule name); if two rows share a key, the later one wins. Reads of templates and agents are then sequential, two calls per non-adopted agent.
2. For each roster agent in file order, skipping agents not in the filter when the filter is non-empty (the filter matches on `slug`, not on `adopt`):
   - Compute the target ref: namespace from settings, name `adopt` if set, else `slug`.
   - **Adopted agent**: add action `skip` on `Agent <ref>` with reason `adopted, not managed here`. No template or agent is read or written.
   - **Otherwise**: add the AgentTemplate action, then the Agent action, each from the object plan below. Template always comes before agent.
   - For each schedule, in order, with `want` = (agent ref, `displayName` or `name`, cron, timeZone, prompt, paused) and `have` the existing schedule with the same agent ref and name:
     - **No match**: `create` action. The reason is the paused note (3.2).
     - **Match with equal cron, timeZone and prompt**: `unchanged`. The `paused` flag is not compared.
     - **Match, any of those three differ**: `update` with reason `cron, timezone or prompt changed`. The update sends the existing schedule's values (id, etag, paused, name, and timeout when non-zero) with only cron, timeZone and prompt replaced.

**Object plan** (template or agent), given the wanted object:

1. Read the current object from the cluster. A read error other than not-found aborts planning (`get <Kind> <ns>/<name>: <err>`). Not-found (the client returns a nil object) means create.
2. Missing: `create` (no reason). Apply calls `Put...` with `update=false`.
3. Present but without label `app.kubernetes.io/part-of=pi-bot`: `skip`, reason `exists and is not owned by pi-bot`. This is the foreign-object rule. Since 2026-11-15, when the template or the agent of a non-adopted entry is skipped this way, every schedule of that entry is also `skip` (reason `agent is not owned by pi-bot`), so a slug that clashes with someone else's agent never creates or overwrites schedules on it (`TestPlanLeavesSchedulesOfForeignAgentsAlone`). Adopted entries still get their schedules.
4. Owned: if the cluster object has a non-empty `pi-bot/group` label, the wanted object's group label is overwritten with it (group preservation). If the cluster has none or an empty one, the roster group (possibly none) stands.
5. Drift is compared with a subset check (4.6.1) on three parts: `spec`, `metadata.labels`, `metadata.annotations`. Changed parts are listed in the reason, joined by `, `, followed by ` changed` (e.g. `spec, labels changed`).
6. No drift: `unchanged`. Otherwise `update`. The object written is the full rendered object, not a patch: labels or annotations that exist in the cluster but are not rendered (for example a `pi-bot/pinned` label added in the cluster while the roster says `pinned: false`) are not copied into it, and the group label is the one carried over from the cluster (step 4). Whether the server replaces or merges was not verified here. At apply time the action first re-reads the object, copies its `metadata.resourceVersion` (if any) into the wanted object, then calls `Put...` with `update=true`. The re-read is deliberate: updating an AgentTemplate makes kagent rewrite the Agent status, so a version captured during planning is stale by the time the Agent update runs. A re-read error fails that action.

#### 4.6.1 Subset comparison

`subset(want, have)` is true when everything set in `want` is equal in `have`:

- Maps: every key in `want` must exist in `have` with a subset-equal value. A missing key matches only when the wanted value is empty (nil, empty string, empty list, empty map). Extra keys in `have` are ignored.
- Lists: must have the same length and match element by element (subset rule on each element). Order matters.
- Anything else: equal when `fmt.Sprint` of both is equal.

Consequences: server-added defaults and `status` never count as drift; removing an `egress` entry or a tool changes list length and is detected. Labels are also checked the other way (since 2026-11-15): a `pi-bot/` label the cluster has and the rendered object doesn't (for example `pinned: true` changed to `false`) is `labels changed`. The group and avatar labels never trigger this, because step 4 carries them over.

### 4.7 Adoption (`adopt:`)

`adopt: <name>` maps the entry to an agent that already exists in the cluster and is not owned by this repo. For such an entry:

- No template or agent is rendered, read or written. The plan shows one `skip` line for `Agent <ns>/<adopt>`.
- Its schedules are still synced, against the adopted agent's ref (the `adopt` name), with the same create/update rules as any other schedule.
- `systemPrompt` is not required. `group` is rejected by validation.
- The entry's `slug` is still validated and must be unique, and is what `-only` and the create request id use.
- Its `tools`, `harness`, `egress` and `description` are still validated (unknown tool and harness are errors) but are never rendered, since no object is written.

### 4.8 Pause and group preservation

Both are the "initial value only" rule of [D5](../../docs/DESIGN.md) and [D9](../../docs/DESIGN.md):

- `paused` is sent only when a schedule is created. An update never changes it, and an `unchanged` schedule is not compared on it. The result is that the app's pause or resume is never reverted. Changing `paused` in the roster for an existing schedule has no effect.
- `pi-bot/group` on an existing, owned object is kept. Changing `group` in the roster for an existing agent has no effect once the cluster has a non-empty group. The cluster value is kept on both the template and the agent independently.
- Timeout is not carried by the roster. A create sends no timeout (kagent applies its default); an update re-sends the existing one.

### 4.9 Apply (`Apply`)

Runs each action that has an apply function (only `create` and `update`), in plan order, sequentially, writing progress to the writer (stdout). A failed action prints `FAILED` and the loop continues; the final error is `<n> actions failed`. There is no retry, no rollback and no concurrency. Because actions are not ordered by dependency beyond "template before agent within one roster entry", a failed template create is followed by an agent create that may also fail.

### 4.10 kagent API calls used

All calls go through `internal/kagent` over gRPC-Web at `<url>/api/<package.Service>/<Method>` (see `internal/grpcweb`, [D1](../../docs/DESIGN.md)). The kagent package is documented separately; this spec only states what the sync uses.

| Purpose | Call | Notes |
|---|---|---|
| List schedules | `ScheduledRunService/ListScheduledRuns`, paged | Page size 100, at most 1000 pages; a repeated page token is an error (`repeated page token`), and running out of pages is `too many pages`. Soft-deleted rows (with a deletion time) are dropped. Result sorted by agent name then schedule name. Called once per run. |
| Create schedule | `ScheduledRunService/CreateScheduledRun` | Carries the agent ref, a `request_id`, and config (name, cron, timezone, prompt, paused). The execution timeout is left unset. |
| Update schedule | `ScheduledRunService/UpdateScheduledRun` | Carries the schedule id, its etag from the list call, and the full config. Optimistic: a stale etag fails the action. |
| Read template | `AgentTemplateService/GetAgentTemplate` | A gRPC not-found status becomes "absent" (nil object); any other error is returned. |
| Create/update template | `CreateAgentTemplate` / `UpdateAgentTemplate` | The object is sent as a structured object (`apiVersion` `api.kagent.dev/v1alpha3`, kind `AgentTemplate`). |
| Read agent | `AgentService/GetAgent` | Not-found becomes "absent". |
| Create/update agent | `CreateAgent` / `UpdateAgent` | Kind `Agent`. |

The create `request_id` is `pibot-<slug>-<schedule name>` (uses the schedule `name`, not `displayName`), truncated to 128 bytes. The cut is by bytes, so a multi-byte name could be split mid-character. A retried create with the same id is meant to be idempotent on the server (see D5); this was not re-verified for this spec.

## 5. Failure modes

| Failure | Behaviour |
|---|---|
| Validation errors | All listed at once, exit 1, no network use. |
| API unreachable, or auth fails, while planning | Planning aborts on the first failing call, exit 1, nothing applied. |
| API error while applying one action | Reported as `FAILED`, remaining actions run, exit 1 at the end. Earlier successful actions stay applied. |
| Stale etag on schedule update, or concurrent edit of an object | That action fails; re-running re-plans against current state. |
| Wanted object rejected by kagent admission (for example an unknown ModelConfig or harness name) | The create or update fails at apply time. The dry run does not catch it. |
| Foreign object with the same name | `skip`. The sync never reports it as an error, so a name collision can go unnoticed. |
| Two roster entries resolve to the same cluster agent (for example a slug equal to another entry's `adopt`) | Not detected; both plans are computed from the same cluster state. |
| Run exceeds 5 minutes | Context deadline; the in-flight action fails. |
| Schedule on a removed roster entry, or an agent removed from the roster | Left untouched in the cluster (no deletes). |
| Schedule renamed in the roster | The new name is created and the old one stays (it is matched by name only). |
| Plan staleness | Apply uses the plan computed in the same process; there is no saved plan file. |

## 6. Security and privacy

- **Secrets**: the roster holds none. The only credential input is the optional `KAGENT_TOKEN` environment variable, which is passed to the client and never printed. Connector credentials live in cluster Secrets created out of band (AGENTS.md §5.1).
- **Scope of writes**: only `AgentTemplate`, `Agent` and `ScheduledRun` objects. Template and agent writes happen only for objects that are new, or carry `app.kubernetes.io/part-of=pi-bot`. Schedules carry no label, so the owner check does not apply to them: a schedule with the same (agent, name) as a roster entry will be updated, whoever created it.
- **Personal data**: `roster.yaml` contains prompts reconstructed from the backup, and the roster file itself is committed content. It must not contain transcript text (AGENTS.md §2). `pibot-sync` never reads `backup/` and prints only object names, cron, time zone and error text, never prompts. Error text returned by the server is printed as received.
- **Network**: the tool talks to the kagent UI/controller endpoint chosen with `-url`. The controller's A2A port must not be exposed beyond the cluster or tailnet (AGENTS.md §4). Identity in the insecure auth mode is `admin@kagent.dev` for every caller.
- **Cluster write approval**: AGENTS.md §7 requires showing the diff and getting the user's OK before applying. The tool supports this with its dry-run default; it has no confirmation prompt.

## 7. Test plan

### 7.1 Existing tests (stdlib `testing`, no cluster)

`internal/roster/roster_test.go` uses an in-memory fake implementing `API` (it records created and updated objects and keeps agents, templates and schedules in maps) and a small sample roster with a pinned, grouped agent with two tools and a paused schedule, plus an adopted agent with an active schedule.

| Test | Covers |
|---|---|
| `TestValidate` | One bad roster triggers all of: DNS-1123 slug, unknown tool, cron macro, 5-field count, duplicate schedule name, missing timeZone, empty systemPrompt, group on an adopted agent. Checks messages by substring. |
| `TestRenderTemplateAndAgent` | Spec model config default, system prompt, tool count, labels (group, pinned), display name annotation, harness default `kagent`, one egress ref for the `github-mcp` tool. |
| `TestPerAgentHarnessAndModelConfig` | Per-agent harness and modelConfig overrides; unknown harness rejected. |
| `TestPlanCreatesThenIsIdempotent` | First plan creates template, agent, schedules; adopted agent is not written; a second plan after applying contains no create or update. |
| `TestPlanSkipsForeignObjects` | A template without the part-of label is `skip` with reason containing `not owned`. |
| `TestPlanUpdatesChangedSchedulePreservingPause` | A cron change on a paused schedule (the roster entry is active) yields exactly one update after apply. The test only counts updates; it does not assert the paused value, because the fake's `UpdateSchedule` does not store the schedule. |
| `TestSubsetIgnoresServerDefaults` | Extra server fields do not count as drift; a changed value does. Empty wanted list matches an absent key. |
| `TestPlanKeepsGroupMovedInTheApp` | After the group label is changed in the cluster, a re-plan has no update. |
| `TestExtraEgressPolicies` | Egress order (tool policy first, then extras) and de-duplication; bad egress name rejected. |
| `TestUpdateUsesResourceVersionAtApplyTime` | An update sends the `resourceVersion` read at apply time, not planning time. |

`internal/roster/load_test.go`: `TestCommittedRosterLoads` loads the committed `deploy/roster.yaml` and asserts it validates and has 27 agents.

There are no tests for `cmd/pibot-sync` (flag parsing, `-only` parsing, output format, exit codes).

### 7.2 Gaps

- No test for `-only` filtering, the output text, `Apply` failure handling (continues, counts failures, returns an error) or the 5-minute timeout.
- No test that a missing `paused` flag leaves a schedule paused when the roster says active (pause is never compared).
- No test of `displayName` as sync key, the request id format or its 128-byte truncation, or of schedule update retaining the existing timeout.
- No test of the not-found path in the real client (`GetAgentObject` returning nil); the fake returns nil directly.
- Validation edge cases untested: group length above 63, prompt over 32 KiB, cron with a name or out-of-range number, two entries adopting one agent.
- The committed-roster test pins the agent count (27) but not schedule counts (44 at the time of writing), so a schedule edit passes silently.
- There are no tests for the `internal/kagent` schedule and object calls the sync relies on (paging, soft-delete filter, not-found mapping).

### 7.3 What proves it works on the cluster

Per AGENTS.md §4.2: after `pibot-sync -apply`, all synced agents are Ready, and a second run reports only `unchanged` and `skip`. That is a manual check, not an automated test.

## 8. Rollout and rollback

Rollout (per AGENTS.md §7):

1. Run `pibot-sync` with no flags (dry run) against the endpoint (tailnet URL, or an SSH tunnel to the controller with `-url http://127.0.0.1:18083`, see AGENTS.md §4.1) and review the plan.
2. Get the user's OK.
3. Re-run with `-apply`, optionally with `-only slug,...` to start with one agent (AGENTS.md §7 asks for one agent end to end first).
4. Run again without `-apply` to confirm `0 create, 0 update`.

Rollback: the tool has no undo and never deletes. To revert a change, edit `roster.yaml` back to the previous content and re-apply: this restores spec, cron, time zone and prompt, but not `paused` or `group` (preserved by design), and not schedules or agents that were newly created (these remain). Removing created objects is manual, with `kubectl delete` for `Agent`/`AgentTemplate` (label `app.kubernetes.io/part-of=pi-bot`) and the app or the gRPC API for schedules. Because everything created carries the part-of label, `kubectl get agents,agenttemplates -l app.kubernetes.io/part-of=pi-bot` lists what the tool owns. Schedules carry no label and are found by agent and name.

## 9. Open questions

Code and docs disagreements (the code is what is documented above):

1. **"Never touches objects without the pi-bot label" does not cover schedules.** Partly resolved 2026-11-15: schedules of an agent whose template or Agent is foreign are now skipped (4.6, step 3). Still open for a pi-bot agent: The docs state it generally: `docs/ARCHITECTURE.md` §7 (`docs/ARCHITECTURE.md:279`) and the `Plan` doc comment at `internal/roster/sync.go:38-39`. In code the label check exists only in the template/agent path (`planObject`). Schedules of a pi-bot agent are matched by (agent, name) alone (the schedule loop in `Plan`), so a same-named schedule created in the UI is updated. Should schedules get an ownership marker (kagent has no labels on them)?
2. **`Plan` doc comment says it "never edits adopted agents"** (`sync.go:38-39`). True for template and agent. It does edit and create schedules for adopted agents, which AGENTS.md §4.2 describes as intended ("their reconstructed schedules were added, paused").
3. **AGENTS.md §5.3 mentions `cmd/schedules` and `--dry-run`** (`AGENTS.md:229, 239`) as the schedule tool. No such command exists; `pibot-sync` covers schedules and uses `-apply` (dry run is the default).
4. **AGENTS.md §5.1 expects connectors beyond the known-tool set** (gmail, google-calendar, google-drive, x, finance, ...). The validator accepts only six RemoteMCPServer names (`roster.go:73`), so a roster cannot reference them until the set is extended in code.
5. **`roster.yaml`'s header comment** (`deploy/roster.yaml:3-4`) says all non-verbatim schedules stay paused. The code only applies `paused` at create, so the cluster state can differ from the file after the user resumes a schedule in the app. The file then no longer shows the cluster's pause state.

Behaviour questions for later specs (not disagreements):

- Pausing and group are not reconciled once set (`sync.go:89-91`, `sync.go:129-134`). Should the tool offer a flag to force them from the roster?
- ~~Label removal is not detected.~~ Resolved 2026-11-15 for `pi-bot/` labels (`droppedLabel`), and for the last egress policy.
- Should two entries resolving to the same cluster agent be rejected in validation (`roster.go:93-145` has no such check)?
- Should `Validate` check `modelConfig`, schedule display-name uniqueness (`roster.go:124-129` compares `Name` only), and cron value ranges (`roster.go:147-166`)?
- Retry safety of create (`request_id`, `sync.go:81-84`) was taken from D5 and has not been verified against the server.
- `DefaultSettings.Egress` maps `github-mcp` to `github-egress` and `linear-mcp` to `linear-egress` (`roster.go:68`). Neither policy is defined in `deploy/egress.yaml`. Both exist in the cluster as pre-existing objects (checked 2026-11-14), so a fresh cluster rebuilt from this repo would render Agents with dangling `egressPolicyRefs`. Should they move into `deploy/egress.yaml`?
- `pibot-sync` cannot change annotations on existing objects: kagent's `UpdateAgent` and `UpdateAgentTemplate` copy only `spec` and `labels` (`core/internal/grpcserver/agent.go:88-89` in the pinned kagent module). A changed `displayName` or `reconstructed` in the roster is reported as "annotations changed" on every sync and never stored. Found 2026-11-14 while applying spec 102, which moved the avatar to a label for this reason.
