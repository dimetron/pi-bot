# 114 SSH proxy for kagent profiles: brief

Updated: 2026-11-16

## Problem

Spec 113 lets a profile go through a proxy, but reaching kagent over SSH still means starting `ssh -D 1080 k3s` or the `kubectl port-forward` tunnel by hand before switching. Without that, the profile just shows "cannot reach kagent". The user asked for it on 2026-11-16: "add connect proxy via ssh".

There is a second reason. AGENTS.md §4.1 notes that a freshly built Go binary on this Mac sometimes can't dial tailnet (100.x) addresses, while system tools can. `/usr/bin/ssh` is one of those system tools, so tunnelling through it is a way around that.

## Goals

- A fourth proxy mode, **SSH**, which takes an SSH destination such as `k3s` (an alias from `~/.ssh/config`) or `user@host[:port]`.
- The app starts the SSH connection itself when the profile is used or tested, sends kagent traffic through it, and stops it when the profile is switched away from or the app quits.
- It reuses the user's SSH setup (config, keys, agent, known_hosts) and never asks for or stores a password.

## Non-goals

- Password or keyboard-interactive SSH login (the connection fails with a clear message instead).
- A Go SSH library (`golang.org/x/crypto/ssh`), which would mean a new dependency plus its own handling of known_hosts and the agent.
- Port forwards (`-L`) to in-cluster services, e.g. `kubectl port-forward` on the remote side. A SOCKS proxy on k3s already reaches everything k3s can reach, including the tailnet kagent URL.
- SSH for the agent computer or Langfuse.

## Options considered

1. **Run `/usr/bin/ssh -N -D 127.0.0.1:<port>` and use it as a SOCKS5 proxy** (chosen). It needs no new dependency, honours `~/.ssh/config`, and works around the tailnet dial quirk.
2. **`golang.org/x/crypto/ssh` in-process.** This needs no subprocess, but it adds a dependency, duplicates config parsing (aliases, ProxyJump, IdentityFile) and the agent and known_hosts handling, and still dials 100.x from the Go binary. Rejected.
3. **`ssh -L` to a fixed remote port.** This needs a known remote target, so it is less general than SOCKS. Rejected for v1.
