# 114 SSH proxy for kagent profiles

Status: Implemented (approved by the user 2026-11-16, as written). Live check with the real ssh pending (see §8).
Updated: 2026-11-16
Code: new `internal/sshproxy`; `internal/settings` (`Proxy`), `internal/desktop` (`profiles.go`), `cmd/pibot/main.go`, `cmd/pibot/frontend/settings.*`
Builds on: [113 kagent profiles](../113-kagent-profiles/design.md)

## 1. Context and problem

See [brief.md](brief.md). Spec 113 profiles support the proxy modes none, system and custom (`http`, `https`, `socks5`). This spec adds the mode `ssh`.

## 2. Goals and non-goals

As in the brief.

## 3. User-visible behaviour

- **Settings → Proxy** gets a fourth option, **SSH (via `ssh -D`)**, with a field **SSH host**, e.g. `k3s` or `admin@100.64.0.10`.
  - Hint: "Uses your `~/.ssh/config`, keys and ssh-agent. Login must work without a password prompt."
  - **Test connection** starts the tunnel, connects to kagent through it, and stops the tunnel again unless that profile is the one in use.
- The **footer tooltip** and the profile list show `via ssh k3s`. While the tunnel starts, the footer reads "Connecting via ssh k3s…".
- **Failure:** the error comes from SSH's own message, e.g. `ssh k3s: Permission denied (publickey)` or `ssh k3s: Could not resolve hostname`. It shows in the footer tooltip and in Settings, like any connection error.
- **The tunnel drops** (network change, sleep): the next kagent call fails, and the app restarts the tunnel and retries that call once. When the restart fails as well, the error shows as above.
- **Launch override:** `-proxy ssh://k3s` (or `PIBOT_KAGENT_PROXY=ssh://k3s`) uses the same mode.

## 4. Design

### 4.1 Settings

- `settings.Proxy{Mode: "ssh", URL: "ssh://k3s"}`. This reuses the `URL` field, so the file format doesn't change.
- `NormalizeProxy` accepts mode `ssh` with `ssh://[user@]host[:port]`. A bare `k3s` becomes `ssh://k3s`.
- The host must match `^[A-Za-z0-9._-]+$` (an alias or a DNS name or IP), the user must match `^[A-Za-z0-9._-]+$`, and the port must be 1–65535. A leading `-` is refused, so the destination can never be read as an `ssh` option.
- SSH mode keeps no password, because none is ever stored.

### 4.2 `internal/sshproxy`

```go
type Manager struct{ /* ssh path, tunnels by destination, mutex */ }
func New(sshPath string) *Manager                        // "/usr/bin/ssh"; tests pass a fake
func (m *Manager) Dialer(dest string) http.RoundTripper  // transport whose proxy is the tunnel; starts it on first use
func (m *Manager) Stop(dest string)                      // ends one tunnel
func (m *Manager) Close()                                // ends all (app quit)
```

- **Start:**
  - Pick a free port on 127.0.0.1 (listen on `:0`, note the port, close).
  - Run `ssh -N -D 127.0.0.1:<port> -o ExitOnForwardFailure=yes -o BatchMode=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=3 [-p port] [-l user] -- <host>` with `exec.Command`. There is no shell; `--` ends the options.
  - Wait until the port accepts a TCP connection, up to 15 s. If ssh exits first, return its last stderr line.
- **Transport:** a clone of `http.DefaultTransport` with `Proxy: http.ProxyURL(socks5://127.0.0.1:<port>)`, wrapped in a `RoundTripper` that:
  - calls `ensure()` before each request, which starts the tunnel if it isn't running;
  - after a dial error to the proxy, restarts the tunnel once and retries, but only for requests whose body is replayable (`GetBody != nil` or no body).
  - gRPC-Web requests are bytes.Reader bodies, so `GetBody` is set.
- **One tunnel per destination**, shared by all profiles that name it.
- **Stopping:** a tunnel stops when no profile in use needs it (`desktop.switchTo` calls `Stop` for the old destination) and on app quit (`Close` from `main` on Wails shutdown). ssh gets SIGTERM, then SIGKILL after 2 s.
- **Process hygiene:** ssh runs in its own process group, and `cmd.Wait` is reaped in a goroutine, so a quit never leaves a zombie. If the app crashes, `ssh -N` does not watch stdin, so the tunnel outlives the crash until it is killed, the network drops (ServerAlive) or the Mac reboots. Accepted risk (inferred, not yet observed): it listens only on 127.0.0.1, and the next launch picks a new port.

### 4.3 Wiring

- `desktop.Transport(p)` gets the Manager (a package variable set by `main`, or a `SettingsConfig.SSH` field) and returns `m.Dialer(dest)` for mode `ssh`.
- `TestProfile` on a profile that isn't in use stops its tunnel afterwards.
- `main.go` creates `sshproxy.New("/usr/bin/ssh")` (falling back to `exec.LookPath("ssh")`) and closes it on shutdown.

## 5. Security and privacy

- No credentials are stored or handled; SSH authenticates with the user's keys and agent. `BatchMode=yes` means ssh never prompts, so a missing key fails fast instead of hanging.
- Host-key checking stays whatever `~/.ssh/config` says (default: ask, which in BatchMode means refuse an unknown host). We don't add `StrictHostKeyChecking=no`.
- The SOCKS port listens on 127.0.0.1 only. Any local process can use it while it is open, which is the same exposure as running `ssh -D` by hand. Noted in Settings.
- `KAGENT_TOKEN` scoping is unchanged.
- No shell, validated destination, `--` before the host: nothing typed in Settings can become an ssh option or a command.

## 6. Test plan

- **`internal/settings`:** `NormalizeProxy` for ssh: alias, `user@host:port`, and rejection of `-oProxyCommand=…`, spaces, empty host and bad port.
- **`internal/sshproxy`**, with a fake `ssh`: the test binary re-executes itself (the `TestHelperProcess` pattern), parses `-D 127.0.0.1:<port>`, and serves a minimal SOCKS5 server on it. Cases:
  - the arguments (BatchMode, ExitOnForwardFailure, `--` before the host);
  - start-up wait;
  - a request reaching an `httptest` server through the tunnel;
  - a fake exiting with "Permission denied", which surfaces in the error;
  - restart after the fake is killed;
  - `Stop` and `Close` leave no process running.
- **`internal/desktop`:** a profile with mode ssh switches with the Manager's transport, and switching away calls `Stop`.
- **Manual:** a profile `k3s` with SSH host `k3s` and URL `https://kagent.example.ts.net`. Expected: the footer shows `via ssh k3s` and agents load, and `ps` shows one `ssh -N -D` while it is in use and none after switching to Default or quitting.

## 7. Rollout and rollback

App-only. Older builds see a profile with mode `ssh`, which their `NormalizeProxy` doesn't know, and `Transport` errors. Inferred: they would fail to switch to it and keep the others. Rollback is to remove or edit that profile.

## 8. As built (2026-11-16)

- `internal/sshproxy`:
  - `New`, `NewCommand` (tests), `Path`, `Transport`, `Start`, `Stop`, `Close`, `Running`.
  - `internal/settings` gains `ParseSSH` and `SSHDest` (`Args` puts `-p`, `-l`, then `--` and the host).
  - `desktop.Transport(p, ssh)` takes the Manager, which comes from `SettingsConfig.SSH`.
- **Stopping ssh:** SIGTERM, then SIGKILL after 2 s. ssh does not get its own process group, so the package builds on Windows too. With a `ProxyJump` or `ProxyCommand`, the helper ssh ends when its parent's pipe closes (inferred).
- **No second ssh after a refusal:** a tunnel that can't start (the key is refused, or nothing listens within 15 s) is not retried inside the same request. That would only run ssh into the same refusal again. A tunnel that dies later is restarted once per failing request.
- **Live check from the build session failed for an unrelated reason:** `ssh k3s` failed with "Permission denied (publickey)" from the sandboxed shell, with or without pi-bot. `k3s` authenticates through the 1Password SSH agent (`IdentityAgent` under `Host *`), which that shell can't use. Inside the app, ssh asks the same agent, and 1Password may show its approval dialog on the first connection. `BatchMode` only stops ssh's own prompts, not the agent's. The live check is left for the user.
- **Tests:**
  - `internal/sshproxy`: a fake ssh with a SOCKS5 server. Covers the arguments, a request through the tunnel, a restart after a kill, the "Permission denied" text, a timeout, Stop and Close, and no leftover processes.
  - `internal/settings` `TestParseSSH`.
  - `internal/desktop` `TestSSHProfile`: switching away stops the tunnel, Test leaves none, and an option-shaped host is refused.
  - `cmd/pibot` `-proxy ssh://…`.

## 9. Open questions

1. Should Test leave the tunnel running for a quick "Use" afterwards? Recommend: no; it stops, and Use starts it again in about a second.
2. Should the app also offer `-L` port forwards, e.g. to `127.0.0.1:18083` for the controller port-forward? Recommend: later, if SOCKS proves not enough.
