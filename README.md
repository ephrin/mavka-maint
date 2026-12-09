# Mavka / Мавка

## macOS app: log alerts

`mavka-maint.app` provides a native setup window, Dock icon, menu bar controls,
local notifications, editable keyword/regex rules, and a saved event list that
opens first. It runs independently of the checkout, CLI installation, and model runtime.
The native UI uses Apple's built-in frameworks; the bounded log matcher uses
Go's standard library. No downloads or external packages are needed.

```sh
make install-app  # build, locally sign, install to ~/Applications
open "$HOME/Applications/mavka-maint.app"
```

Choose a diagnostic log folder in the app and enable notifications. Starter
rules are CLI/authorization → Info, denied/error → Warning, and export →
Critical. Edit, disable, delete, or test rules in **Rules**. These are text
matches, not verified credential-access events. The app never shows or saves raw
log text in alerts. The latest 500 event summaries remain visible across restarts.
Expand an event for source evidence and notification delivery status. Optional
helper-log monitoring and a live, redacted `op` process preview can show a running
command, vault/item selectors and requested field labels before you approve a
1Password prompt. Secret values remain hidden. The grant still covers an account
session; a preview does not limit or prove its access. For completed commands,
use 1Password → Developer → CLI → Activity.
See [setup, request details, privacy, limits, and uninstall](docs/MAC_APP.md).

Rules can also be configured in
`~/Library/Application Support/mavka-maint/rules.json`; the app reloads valid
edits automatically. `mavka-maint alerts validate`, `alerts test`, and
`alerts apply --file FILE` support terminal/AI configuration. See the
[file format and workflow](docs/ALERT_RULES.md).

For contributors, see the [developer guide](docs/DEVELOPMENT.md) for architecture,
builds, test isolation, configuration protocols, and repository hygiene.

## Local maintenance CLI

`mavka-maint` is a distinctly named, compiled local maintenance launcher. It runs
the downloaded Qwen3.5-9B model through llama.cpp and a restricted Qwen Code
terminal interface. English and Ukrainian requests use the same local model.

```sh
mavka-maint                             # interactive conversation
mavka-maint ask "Check disk space"
mavka-maint ask "Перевір вільне місце на диску"
mavka-maint ask --scope /path/to/app/logs "Explain the error in app.log"
mavka-maint doctor --verify-model
mavka-maint stop                        # release model memory
```

The executable is installed at `~/.local/bin/mavka-maint`, already on this Mac's
PATH. It runs from any directory, independently of Codex and this checkout.
No shell alias or startup-file edits are needed. `mavka-maint --version` identifies
the binary; `mavka-maint help` lists commands. Put options before the question.

Mavka provides bounded administrative diagnostics, four supervised file-repair
recipes and a supervised failed user-service restart. The model can inspect and prepare plans; a separate local executor
requires your terminal approval to change a target. Root sessions, arbitrary shell
commands, deletion, unlisted service operations and network-setting changes remain disabled.
This is not the fully accepted general administrator in PROJECT_PLAN.md.

## Approved repairs

| Recipe | Exact change |
| --- | --- |
| `private-mode` | Owner read/write, preserve owner execute, remove group/other POSIX permissions |
| `owner-write` | Add owner write permission to a readable file; preserve other permissions |
| `json-bom` | Remove a leading three-byte UTF-8 BOM only if the remaining JSON is valid |
| `normalize-crlf` | Convert CRLF to LF in supported text/configuration/script files; never execute scripts |
| `service-restart` | Start a selected failed/stopped user LaunchAgent once; verify stable PID; rollback returns it to stopped |

```sh
mavka-maint ask --scope /path/to/app "Validate app.json and prepare a supported repair"
# Or prepare a deterministic plan directly:
mavka-maint repair plan --scope /path/to/app json-bom app.json
mavka-maint repair show PLAN_ID
mavka-maint repair apply PLAN_ID
mavka-maint repair rollback PLAN_ID
```

Exit interactive chat before applying a plan. The executor displays its own
target/effect/verification/rollback review and asks you to type the exact plan ID
and fingerprint in your controlling terminal. Piped input, chat text, model tool
arguments and `--yes` cannot approve it. Plans expire after 30 minutes; changed
targets are rejected before and after approval.

Targets must be your own readable regular files, at most 1 MiB, directly inside
the selected directory. Symlinks, hard links, hidden/credential filenames, special
files and group/other-writable scope directories are refused. Unreadable files
(including mode `000`) require manual recovery. POSIX mode verification does not
establish that ACLs grant no access or that an application works.

Original bytes for content repairs and original mode/identity metadata are kept
privately under `~/.local/state/mavka-maint/repairs/`. Rollback verifies the backup
and refuses to overwrite later edits. `repair list` shows plans and status;
`repair forget ID` removes an unattempted plan. History cleanup retains backups.

Service planning additionally requires `--service LABEL` and its exact XML plist.
Only existing, loaded non-Apple user agents with a narrow set of settings and no
automatic reactivation are supported. A service runs with its normal launchd
permissions. Rollback cannot undo its application/data/network side effects.
See [service selection, approval and recovery](docs/SERVICES.md) before use.

## 1Password log-change notifications

```sh
mavka-maint watch-1password --check
mavka-maint watch-1password --test-notification
mavka-maint watch-1password --duration 1h
```

This standalone macOS command checks the current user's standard 1Password
diagnostic log directory every two seconds and requests a native notification
when regular `.log` files change. It inspects only file metadata, never log
contents or vault data. **An alert means diagnostic logs changed, not that a
credential was accessed.** It cannot identify the requesting application, item,
or field and is not a complete access audit.

Existing files establish the baseline without an alert. Append, truncate,
replacement, creation and deletion are detected through metadata snapshots;
changes between snapshots can be missed. Alerts are grouped to at most one every
30 seconds. Use `--terminal-only` for console alerts. Ctrl-C stops the watcher;
the default duration is one hour and the maximum is 24 hours. Pending grouped
alerts are discarded when it stops. No login item or persistent service is
installed, no history is saved, and no model or network connection is started.

The command watches only
`~/Library/Group Containers/2BUA8C4S2C.com.1password/Library/Application Support/1Password/Data/logs`.
It rejects symlink ancestors, skips linked/special files, and fails if more than
200 directory entries are present or access is lost. It does not modify
1Password files or permissions. If macOS denies access, run it from your own
terminal and authorize that app's access if macOS requests it. Notification
visibility depends on macOS notification settings for the AppleScript sender
(often Script Editor) and Focus; successful submission does not confirm a banner
appeared. This command is not exposed to the model through MCP.

## Installation

This Mac reuses its existing Go, Node.js, llama.cpp, and
`~/models/Qwen3.5-9B-Q4_K_M.gguf`. No new model or hardware was required.

```sh
./scripts/setup-online.sh  # explicit online step; pinned Qwen Code + lockfile
make check
make install              # offline Go build; copies cached Qwen Code
```

The local cache under `.runtime/qwen` is reusable offline. `make install` does
not download dependencies. Go uses only the standard library with module and
toolchain downloads disabled. See `config/versions.json` for pinned versions,
model provenance and checksum. Qwen Code upgrades require a tool-policy audit.

`mavka-maint setup` creates its own configuration without replacing existing
settings. Edit `~/.config/mavka-maint/config.json` to set another local file or
runner path. The endpoint always uses IPv4 loopback; context is capped at 8192.
`start` is idempotent; `ask` and `chat` start the model automatically. `health`
checks the managed, authenticated endpoint. The model remains loaded until `stop`.
In interactive chat, Ctrl-C cancels generation; `/quit` exits the interface.

## Diagnostic boundaries

`inspect system|disk|memory|processes|services|network` runs fixed macOS commands.
Additional diagnostics: `service LABEL`, `process PID`, `ports PORT`, `dns`,
`routes`, `proxies`, `pressure`, and `security` (SIP/Gatekeeper/FileVault status).
Process inspection reports visible PID/command/UID identities through unprivileged
`lsof`; per-process CPU/RAM measurements are unavailable in this sandbox.
Scoped `stat FILE`, `json-check FILE`, `plist-check FILE` and `text-check FILE`
inspect permissions, configuration syntax, BOMs and line endings without writes.
`inspect --scope DIR list .` and `inspect --scope DIR read app.log` inspect only
the explicitly selected directory. There is no recursive full-disk scan.
`inspect reference Linux` searches the embedded offline notes.

Only `inspect` and `propose_repair` are registered as MCP tools. Applying,
approving or rolling back a repair is never a model tool. Qwen runs in minimal
mode with all audited built-ins denied, no global skills/hooks, and no fallback.
Its OS sandbox allows network access only to the configured local model port and
writes only to ephemeral session state and proposed-plan storage. It cannot write
host targets, forge execution records, or read repair backups and common credential
stores. Child tools inherit these restrictions. The model runner separately uses
its offline, loopback-only profile.
Normal launch never downloads, logs into a hosted account, or changes the host's
network settings. Telemetry and automatic updates are disabled.

Diagnostics have fixed arguments, eight-second timeouts, and 8 KiB output bounds.
The service executor separately bounds private state reads to 64 KiB and allows
twenty seconds for kickstart to respect launchd's restart throttling.
Directory reads stop at 200 entries. Hidden/credential paths, symlinks, hard links,
special files, and binary contents are excluded. Common credential values are
redacted; redaction is not a general secret classifier. Use a narrow non-sensitive
scope. Three failed tool calls or twelve total calls stop tool use for that
session. Cancellation terminates the Qwen process group and its child tools.

Only one conversation and one model runner are managed at a time. Temporary
session records live in private directories and are removed on exit. Use
`mavka-maint history-clear` to remove abandoned records after a crash. The private
runner log is at `~/.local/state/mavka-maint/runner.log`.

See [security boundaries and residual risks](docs/SECURITY.md),
[evaluation](docs/EVALUATION.md), [offline recovery and uninstall](docs/OFFLINE.md),
the [isolated acceptance design](docs/ACCEPTANCE_SUITE.md),
and [progress](docs/PROGRESS.md). The model/service integration runners now require
the dedicated offline macOS guest and its controller contract; they refuse host
execution before creating fixtures. VM setup is still incomplete; see evaluation.
Broad privileged administration, live Linux,
a complete reference library and portable runner cache remain later milestones.
