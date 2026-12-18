# 114 SSH proxy: plan

Updated: 2026-11-16. Branch `feat/114-ssh-proxy` in `.worktrees/114-ssh-proxy`.

1. `internal/settings`: `ProxySSH`, `ParseSSH` / `SSHDest` (refusing option-shaped hosts), `NormalizeProxy`, `Host`, `Redacted`. Tests. ✅
2. `internal/sshproxy`: Manager, tunnel start/wait/stop, transport with one restart, stderr tail. Fake-ssh tests under `-race`, no leftover processes. ✅
3. `internal/desktop`: `Transport(p, ssh)`, `SettingsConfig.SSH`, stop the old tunnel on a switch and after Test. `TestSSHProfile`. ✅
4. `cmd/pibot`: Manager created and closed, `-proxy ssh://…`. Test. ✅
5. Frontend: the SSH option, the host field and hint, `via ssh …` in the list and the menu, "Connecting via ssh …". ✅
6. Docs: AGENTS.md, ARCHITECTURE.md, README. ✅
7. Live check, for the user (needs the 1Password agent):
   - `go run ./tmp/sshlive k3s https://kagent.example.ts.net`, or a k3s profile with SSH host `k3s` in the app.
   - Check `pgrep -fl "ssh -N -D"` while it is in use and after switching away. ⏳
