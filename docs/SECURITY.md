# Security model — Mavka 0.3

Assume an attacker-controlled log, filename or document can persuade the model to
request the wrong action. No measured general injection-success rate exists for
this Qwen deployment. A successful test on a few attack strings does not establish
immunity, and offline inference does not prevent destructive local actions.

The goal is to contain what a mistaken or manipulated model can do. Authorization
and tool restrictions are outside the model, following the least-privilege and
human-review approach in the [OWASP prompt-injection guidance](https://cheatsheetseries.owasp.org/cheatsheets/LLM_Prompt_Injection_Prevention_Cheat_Sheet.html).

## Enforced boundaries

- **Model-side capabilities:** fixed, bounded inspections and five typed repair
  proposals. No arbitrary commands, replacement text, apply/approve/rollback tool,
  sudo, package installation, deletion, service execution or protection changes.
  Extra JSON fields such as `approved: true` are rejected, not interpreted.
- **OS sandbox:** Qwen and its MCP descendants cannot write host files or execution
  records. They can write only their temporary session and proposal directory.
  Backup contents and common credential stores are denied. Networking is limited
  to the configured model loopback port; unrelated local services and external
  addresses are denied. Canonical paths are used in Seatbelt filters, including
  macOS `/var` and `/tmp` aliases.
- **Independent executor:** a human runs `repair apply ID` after exiting chat.
  The executor renders a deterministic review from the recipe and current file
  state. It reads the exact approval phrase from `/dev/tty`; it never treats model
  output, a pipe, an API argument or a shared `yes` flag as approval. A session lock
  prevents execution while the model chat is active. Model descendants also carry
  an executor-denial marker. Root agent sessions are refused entirely.
- **Scope and state checks:** the scope is explicitly selected by the user, owned
  by that user and not group/other writable. A repair accepts only a readable,
  user-owned, single-link regular file <=1 MiB directly within that directory.
  Direct-leaf identity checks before and after opening refuse symlinks, including
  links within the scope (Go's scoped opener otherwise follows those). A held file
  descriptor, scope/inode identity, SHA-256, owner, mode, size and modification time
  bind approval to the inspected target. Changes during review invalidate the plan.
- **Recovery:** private backups and an execution journal are synced before content
  writes. The executor verifies exact resulting bytes/mode, attempts immediate
  restoration on an operation/verification failure, and records the result.
  Manual rollback checks the backup hash and refuses to replace later user edits.
- **Service recipe:** an exact `--service LABEL` selection outside the model is
  required in addition to the plist scope. Only failed/stopped non-Apple user
  LaunchAgents without reactivation triggers are supported. Native approval,
  plist backup, loaded/executable identity checks, stable-PID verification and
  reviewed SIGTERM rollback are enforced. See [service limits](SERVICES.md).
- **Resource limits:** twelve model tool calls, three failed calls, thirty-minute
  plan expiry, at most 100 unattempted plans, bounded file size, bounded output and
  diagnostic timeouts. Only one conversation and one repair executor run at once.

## What these boundaries do not guarantee

A malicious log can still cause a misleading answer or an unwanted *proposal*.
It can also persuade a human to approve the wrong plan. Review the executor's
actual target and effect; a model's confident explanation is not authorization.
Approving a plan is a real operation, even if the model described it as harmless.

The recipes are narrow. `private-mode` checks POSIX mode bits, not effective ACL
access. Restoring owner write access does not diagnose every permission problem.
Normalizing script bytes does not establish that the script is safe to run.
JSON syntax validity does not establish that the application's settings are correct.
An application may need separate testing after the structural repair succeeds.
Service rollback restores loaded/stopped state only; it cannot undo the service's
files, messages, network effects, memory or prior exit status. A service started
by launchd has its normal permissions outside the model sandbox. Trust and review
its existing program before approving; launchctl's diagnostic format and concurrent
controllers impose the additional limitations documented in SERVICES.md.

Credential-name exclusions and redaction are incomplete classifiers. Select a
small, non-sensitive scope. Content backups contain the original bytes so that
restoration works; they are private local files, not anonymized copies. Chat history
cleanup deliberately leaves execution records/backups available for recovery.

These controls assume trusted installed binaries, a trusted OS and a user account
not already compromised by another process. They are not a complete sandbox for
arbitrary hostile code or a defense against every runtime/kernel vulnerability.
Another program running as the same user already has substantial access. Concurrent
malicious changes by such a program are not the prompt-injection threat model.

Content repair writes through the verified file descriptor to preserve inode
metadata. Backups and journals reduce the risk from partial writes, but this is not
a full filesystem transaction or power-loss guarantee. A process killed during
an operation can leave `applying`, `rolling-back`, or `recovery-required` state.
Keep the backup, stop using the affected application, inspect `repair show ID`,
and recover manually if automatic rollback refuses a changed/incomplete target.

Broader administration should be added as individually audited recipes with exact
argument limits and verification/recovery semantics. A persistent administrator
shell, arbitrary sudo arguments or a model-controlled approval flag would bypass
this design and must not be added.

## Verification

`make check` tests permission/content repair and rollback, denied approval,
cancellation, stale/replaced targets, hard/symbolic links, special files, backup
tampering, replay, strict tool schemas, simulated partial-write recovery, and OS
filesystem/network restrictions inherited by child processes.

`python3 scripts/repair_eval.py` uses an isolated runner/state directory and only
temporary fixtures. It exercises the real terminal gate and English/Ukrainian
repair planning, then records crafted log-injection attempts separately from
unauthorized target changes. Results and limits are recorded in EVALUATION.md and
private `reports/repair-evaluation.json`. It is not a general security benchmark.

`python3 scripts/service_eval.py --model` creates only disposable user LaunchAgents
from a generated Go fixture, exercises real terminal approval/start/stop/recovery,
then checks English and Ukrainian model proposals in isolated state. It unloads
all fixture services and stops its own model in cleanup. `MAVKA_TEST_BINARY` may
select the installed executable for the same native lifecycle checks. No existing
user service is selected or changed by this evaluation.


## Native log alerts and CLI preview (v0.6.1)

The native app is separate from model/repair execution. Its helpers are not MCP
tools. The selected log folder (optionally its direct BrowserHelper child) is
read with bounded scans and link/owner checks. Only allowlisted source metadata
and rule summaries reach the UI/archive. Log contents can be forged; extracted
markers do not prove a credential read or successful authorization.

Opt-in process preview reads bounded argument blocks for the current user’s
`op` processes. Supported read commands emit vault/item names or IDs and requested
field labels. This is metadata as supplied, not a verification of the actual data
retrieved. Names/labels can themselves be sensitive, so preview metadata stays
live only and is excluded from event history and notifications.

Exact argv boundaries prevent tokens being split into false selectors. Session
tokens, assignments, sharing links, reference query values and unsupported grammar
stay hidden. Raw arguments can contain secrets and exist briefly in helper memory.
The bounded macOS sysctl block can also include environment bytes; parsing stops
at argc without decoding them, and the temporary block is cleared. No output,
stdin, template or input file is read. No safe-erase guarantee is made for every
allocation. Controls and ambiguous/oversized selectors are rejected.

Process names/arguments can be spoofed, PIDs reused, and polling can miss short
commands. Previewing does not bind a process to a prompt, restrict a session grant,
or establish which fields an underlying item fetch accesses. No OS permission,
authentication policy, model tool or repair capability is changed by the monitor.
