# Offline operation and recovery

Use `mavka-maint start`, `health`, `chat`/`ask`, and `stop`. All normal model
traffic goes to `127.0.0.1:28173`; only local files are used. No hosted login or
API subscription is needed. The randomly generated endpoint key is stored in an
owner-only file and never placed on a command line.

If startup fails, run `mavka-maint doctor --verify-model`, then inspect
`~/.local/state/mavka-maint/runner.log`. A missing model, Qwen cache, Node.js,
llama-server, or macOS sandbox is reported rather than downloaded. Restore the
specific compatible dependency from your cache; otherwise prepare it later
online. `config/versions.json` records the verified versions. Runtime libraries
belonging to the existing Homebrew llama.cpp installation are still required.

The source and Qwen package cache support rebuilding/reinstalling the launcher
offline. The entire Go toolchain, Node.js and llama.cpp distribution are reused
host installations, not a complete self-contained disaster-recovery bundle.
Do not delete or upgrade those components while relying on offline startup.

Stop the model to release memory. On startup timeout the launcher requests its
supervisor to stop. A lock prevents two supervisors; a private Unix socket controls
the owned child, avoiding stale-PID termination of unrelated processes. If a
supervisor crashes and leaves an orphan, inspect its identity manually before
termination. Do not kill every llama-server process indiscriminately.

Version 0.2 supports four reviewed file recipes through `mavka-maint repair`.
The model cannot execute them. Exit chat, review `repair show ID`, then use
`repair apply ID` to approve the concrete operation in your terminal. Use
`repair rollback ID` to restore verified original bytes/mode. It refuses later
edits rather than overwriting them. See README.md and SECURITY.md for exact limits.

Repair plans, original-content backups and execution records are stored under
`~/.local/state/mavka-maint/repairs/`, with private directory/file permissions.
Do not delete that directory while you still need rollback. An interrupted or
failed operation may require manual recovery; `repair show ID` reports its state.
Version 0.3 adds a separately selected failed-user-service restart. It backs up
the plist/state, verifies a stable PID and can return the verified job to stopped
after terminal approval. It cannot undo application side effects or force a process
to exit. See SERVICES.md for eligibility, failure states and recovery. No recipe
changes ownership, ACLs, launch configuration, DNS settings or system protections.

The native alert app is independent of the model runtime. Its offline setup,
optional login item, private rules file, and separate uninstall command are
documented in [MAC_APP.md](MAC_APP.md).

## Uninstall

Stop any foreground `mavka-maint watch-1password` command with Ctrl-C before
uninstalling. It also stops at its duration limit and has no saved state or
LaunchAgent to remove. `mavka-maint stop` controls the model, not foreground
log watchers.

```sh
make uninstall
```

This stops the Mavka-owned model and removes its installed executable. It retains
project-owned configuration and caches for recovery. It never removes the reused
model at `~/models`, Homebrew llama.cpp, Node.js, Go, or shell configuration.

After uninstall, these exact Mavka-owned directories can be removed if you want
to discard the configuration, endpoint key, logs, **repair backups**, and Qwen cache:

```sh
rm -rf "$HOME/.config/mavka-maint" \
       "$HOME/.local/state/mavka-maint" \
       "$HOME/.local/share/mavka-maint"
```

The checkout's `bin/`, `.runtime/`, and `reports/` are generated/cache directories.
Removing them is independent of the installed command. The maintenance CLI installs no LaunchAgent or system service. The native app
has its own opt-in login item. This launcher requires a bootable macOS host.
