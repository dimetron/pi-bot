# 118 Workspaces and shell: brief

Updated: 2026-11-17

## Problem

kagent sandboxes (Substrate actors from a SandboxTemplate, e.g. `skills`) can
only be driven by agents through `kagent-api` MCP tools. A person has no way to
see them in PiBot or open a shell in one. kagent's API cannot host a shell
today: it proxies the guest `ateenv.v1alpha.ProcessService` for `StartProcess`,
`GetProcess`, `StreamProcessOutput` and `SignalProcess`, but not
`WriteProcessInput`, so nothing can write to a process's stdin
(`go/core/internal/grpcserver/sandbox_guest.go` at kagent `eb42f649`; it falls
through to `Unimplemented`).

## Goals

- A **Workspaces** sidebar tab in PiBot: list, create, suspend, resume and
  delete sandboxes.
- An interactive **shell** in a sandbox from the app: a real terminal (echo,
  line editing, colours, Ctrl-C, full-screen programs, resize).
- It works over every kagent profile, including the SSH proxy profile
  (spec 114, `ssh://k3s`), through kagent's API and its authorization.

## Non-goals

- A shell in an agent's chat session actor. kagent refuses guest calls that
  target Sessions, and this spec does not change that.
- Going around kagent to atenet-router the way `ax ssh` does (option A in the
  conversation): it bypasses kagent's authorization and needs a router
  allow-list change.
- File browser, upload or download (FileSystemService). Possible follow-up.

## Options considered

| Option | Verdict |
|---|---|
| A. Dial atenet-router directly with `ate-target-actor` and a minted podidentity cert (google/ax `ax ssh`) | Rejected: skips kagent auth, cluster allow-list change, unclear for session actors. |
| **B. Add `WriteProcessInput` to kagent's sandbox guest proxy**, then the ax-studio terminal technique (`script(1)` gives the shell a PTY inside the guest) | **Chosen** by the user (2026-11-17). About 30 lines in kagent, mirrors the existing `WriteFile` proxy. |
| C. FIFO in the sandbox fed by `WriteFile` | Rejected: untested, depends on `WriteFile` writing into a pipe instead of replacing the file. |

How google/ax does it (reference, `tmp/ax`, `tmp/ax-studio`): `ax ssh` runs
`StartProcess{stdin:true}`, copies stdin with `WriteProcessInput`, forwards
signals with `SignalProcess` and follows `StreamProcessOutput`. ax-studio starts
`script -qefc "stty rows R cols C; exec bash -i" /dev/null` remotely for a PTY,
falls back to a line-mode `sh -i` when `script` is missing, and renders with
xterm.js.
