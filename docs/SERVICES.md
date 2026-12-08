# Supervised user-service restart — v0.3

`service-restart` starts an existing, loaded user LaunchAgent that is currently
stopped and has a recorded nonzero exit code. It does not replace configuration,
bootstrap an unloaded service, enable/disable anything, or kill a running instance
to restart it. The target is always `gui/<your UID>/<selected label>`.

Select both the directory containing its plist and the exact label:

```sh
mavka-maint repair plan --scope "$HOME/Library/LaunchAgents" \
  --service org.example.worker service-restart org.example.worker.plist
mavka-maint repair show PLAN_ID
mavka-maint repair apply PLAN_ID
mavka-maint repair rollback PLAN_ID
```

Or ask the local model to prepare the same plan:

```sh
mavka-maint ask --scope "$HOME/Library/LaunchAgents" --service org.example.worker \
  "Inspect the failed service and prepare its restart plan using org.example.worker.plist"
```

Exit chat before applying or rolling back. The independent executor displays the
service, plist, existing program arguments, executable hash, expected effect and
rollback limitations. Type its exact approval phrase in your terminal. Neither
the model nor a pipe can approve the operation. The model cannot select another
label, supply command arguments, edit the plist or execute a service operation.

## Supported services

- Your own GUI-domain LaunchAgent; `com.apple.*` labels and system/other-user
  domains are refused. The loaded definition must match the selected plist.
- A readable, user-owned, single-link XML `.plist` <=1 MiB directly in the scope.
  The scope and plist cannot be group/other writable. Symlinks are refused.
- Only these plist keys: `Label`, `Program`, `ProgramArguments`, `RunAtLoad`,
  `KeepAlive` (false only). `RunAtLoad` is allowed because the service is already
  loaded; this recipe never reloads it. Sockets, Mach services, timers, watchers,
  KeepAlive policies and all other keys are refused in this first implementation.
- An existing absolute program path, with at most 32 existing arguments. Its
  resolved executable must be owned by you or root, regular, single-link,
  executable, <=256 MiB, not group/other writable and without setuid/setgid bits.
- A loaded, enabled, stopped service with a recognized failed exit. Healthy idle
  jobs, running jobs, disabled jobs and unrecognized state are refused.

These limits exclude many application agents. Do not remove their launchd settings
to make them fit the recipe. Unsupported services require a separate reviewed
procedure.

## Verification, backup and rollback

Before starting, Mavka captures the plist bytes in a private backup and syncs an
execution journal. Approval is bound to the plist/scope identity and hash, resolved
executable identity and hash, loaded configuration fingerprint, enable override,
launchd instance identity, run count and stopped/failed state. These are checked
again after terminal approval.

The only start operation is fixed `launchctl kickstart -p gui/UID/LABEL`.
The executor requires the expected new PID and run count, unchanged configuration,
and five seconds of stable process liveness. This is **not application-health
verification**: an alive process can still be malfunctioning. No arbitrary health
check command or network probe is accepted from the model.

Rollback checks the backup checksum and refuses a changed plist, executable,
configuration or later service instance. After a separate approval, it sends only
SIGTERM to the verified job and checks that it remains loaded but stopped. It
does not force-kill a process that will not exit. A failed or cancelled restart
also attempts bounded restoration; uncertain ownership/state or a failed stop
is recorded as `recovery-required`, never silently declared restored.
If a start times out or is cancelled before launchctl confirms a PID, the request
may still be pending in launchd. Without evidence of a completed stopped run,
the executor records uncertainty and requires manual recovery rather than claiming
that cancellation undid the start request.

**Rollback restores lifecycle state, not application effects.** It cannot restore
the old process memory or original failed exit code, nor undo files written,
messages sent, database work, network traffic or other effects of the service.
Only approve restarting a service whose existing program and behavior you trust.
The service starts under launchd with its normal user permissions, outside the
model sandbox; the model's network/file restrictions do not sandbox that service.

State and backups remain under `~/.local/state/mavka-maint/repairs/`. Mavka never
rewrites or automatically restores the plist, since this recipe does not change
it. Interrupted `applying`/`rolling-back` records may require manual recovery:
inspect `repair show ID` and `inspect service LABEL`; do not blindly retry or kill
a PID from an old record. Uninstall retains backups and does not stop user services.

## Compatibility and remaining limits

Apple documents `launchctl print` as diagnostic output, not a stable API. The
parser recognizes the tested local macOS format and fails closed on unknown fields,
activation properties or missing identity data. OS updates can make a previously
supported service unavailable. There is no fallback to guessing, root or a shell.
The fixed commands and every poll are bounded; reads have eight-second limits,
kickstart has a twenty-second limit for launchd throttling, and stopping has a
separate bounded verification window. No retries loop indefinitely.

Another controller can race between a state check and a launchctl request;
launchctl offers no atomic compare-and-start/stop primitive here. Do not manage
the same job concurrently. The checks reduce accidental races; this is not a
defense against malicious software already running as your user. Runtime-loaded
libraries, interpreter scripts, data and application-level state are not fully
snapshotted by the executable hash.

Sources: installed `man launchctl` and `man launchd.plist`, inspected 1 December
2026; Apple's [launchd job guide](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html).
