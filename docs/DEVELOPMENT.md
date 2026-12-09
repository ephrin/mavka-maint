# Developer guide

User setup belongs in [MAC_APP.md](MAC_APP.md), the file format and terminal/AI
workflow in [ALERT_RULES.md](ALERT_RULES.md), and maintenance CLI usage in the
root [README](../README.md). Read [AGENTS.md](../AGENTS.md) before changing code.
The project-wide acceptance plan is [PROJECT_PLAN.md](../PROJECT_PLAN.md);
measured outcomes and unresolved gaps are recorded in [EVALUATION.md](EVALUATION.md)
and [PROGRESS.md](PROGRESS.md). Do not describe fixture tests as full acceptance.

## Build and checks

Use Go 1.24 or newer. Native UI builds require macOS 13+ and Apple's command-line
Swift tools. No third-party Go modules or new packages are required. Make exports
`GOTOOLCHAIN=local`, `GOPROXY=off`, and `GOSUMDB=off`.

```sh
make check       # go vet and all Go tests
make build       # bin/mavka-maint
make mac-app     # native app with embedded helper; verifies ad-hoc signature
make install    # existing user PATH directory; protects unrelated executables
make install-app # ~/Applications; quit the current app before updating
```

The macOS app requires neither the Qwen cache nor llama.cpp. They are separate
maintenance CLI dependencies. `scripts/setup-online.sh` is an explicit online
setup step; never add downloads to normal startup or build paths. Existing
runtime/model files must be preserved during cleanup and uninstall.

## Source map

| Location | Responsibility |
| --- | --- |
| `cmd/mavka-maint` | Public CLI entry point and cancellation |
| `internal/app/cli.go` | Command routing; alert commands bypass model startup |
| `internal/app/alert_config.go` | Rules JSON defaults/validation, revision checks, private atomic saves, `alerts` CLI |
| `internal/app/alert_history.go` | Fixed metadata archive, bounded validation, newest-first retention and private atomic writes |
| `internal/app/alert_evidence.go` | Allowlisted log markers, timestamp/PID extraction and archive validation; never raw line export |
| `internal/app/op_preview.go` | Bounded own-user process discovery and identity checks; no `op` execution |
| `internal/app/op_argv*.go` | macOS argument boundaries via fixed sysctl; bounded decoding and synthetic process tests |
| `internal/app/op_selectors.go` | Strict read-command grammar; emits only requested metadata, never values |
| `macos/EventDetails.swift` | Event evidence, delivery explanations and transient CLI preview |
| `internal/app/alert_rules.go` | Bounded matching, file rotation/truncation, per-rule cooldown, fixed JSON output |
| `internal/app/watch_onepassword.go` | Metadata-only watcher and safe directory traversal |
| `macos/RulesFile.swift` | Codable rules protocol and shared bounded helper process transport |
| `macos/AlertStore.swift` | Accepted configuration, event archive queue, reload timer, monitoring lifecycle and notifications |
| `macos/Views.swift` | SwiftUI dashboard, rules, settings, rule editor |
| `macos/main.swift` | App lifecycle, menu bar, single instance, window/menu setup |
| `macos/Icon.swift` | Build-time AppKit icon generation |
| `scripts/build-macos.sh` | Bundles Go/Swift binaries, generates icon in a temporary directory, signs locally |
| `config/alerts.example.json` | Portable example; never copy private installed settings into the repo |
| `internal/app/*repair*.go`, `service_definition.go` | Separate reviewed repair executor and narrow recipes |
| `internal/app/model_sandbox.go`, `mcp.go`, `qwen_tools.go` | Model restrictions and inspect/proposal tools |

## Rules configuration protocol

The app uses the exact Go parser used by the CLI. `alerts init --stdin --json`
creates `rules.json` only when absent. `alerts read` returns `{revision,config}`;
`revision` is SHA-256 of the actual file bytes. UI saves use
`alerts apply --stdin --json --expect-revision HASH` so stale editors cannot
silently overwrite a newer file. These helpers are not model MCP tools.

Reads reject unsafe files and directory traversal through symlinks. The installed
file is owned by the user, has one hard link, and uses mode `600` inside mode
`700` state. Candidate files may be readable by others, but not writable by them.
The writer validates before opening the destination, serializes CLI writers with
`rules.lock`, checks the current bytes again, and atomically renames a synced
private temporary file. External editors do not share the lock; a final
check/rename race with a simultaneous editor is still possible.

The app reads every two seconds on a utility queue; unchanged revisions avoid
reapplying state. A command is terminated after five seconds, with a one-second
kill fallback. Each request and response is bounded to 128 KiB. Generation IDs
reject callbacks from superseded reads and shutdown. Invalid edits preserve the
accepted configuration; invalid startup waits rather than using an unverified
cache. The rule editor holds its opening revision until save.

Rules/cooldown/helper-scope edits restart monitoring at EOF; notification edits do not.
`monitoringRequested` distinguishes an explicit user pause from a pause caused
by an empty/disabled rules list. File changes can resume the latter, but cannot
resume an explicit pause. The last accepted preferences are cached in
`settings.json` for migration and continuity; `rules.json` remains authoritative.
Log folder/bookmark, login registration, and OS permissions are outside the
rules document. Preserve that boundary.

`ViewState` aliases `SwiftUI.State` for the command-line SDK used by this project;
do not replace it with a macro-dependent wrapper without testing the CLI build.
Native code currently uses Swift 5 language mode and main-actor UI state.

## Event history and folder access

`alert-history read|add|clear|notification` is an internal app protocol with a fixed
`events.json` destination under the app state directory. It is not an MCP tool
and model sessions are refused. `add` accepts one metadata record of at most
4 KiB; the archive accepts at most 500 records / 1 MiB. Records contain UUID,
RFC3339 date, rule title, level, count, fixed detail/source label and kind
(`match`, `notice`, `status`), plus optional `evidence` and `notification`.
Evidence contains a relative safe log filename, an allowlisted marker kind,
optional RFC3339 timestamp and optional PID. Each cooldown group retains only
one representative matching line’s metadata. The `notification` action accepts
only UUID/status and updates an existing record without resurrecting cleared
records. Status is an enum, never a raw system error. Missing new fields remain
compatible with old archives. Unknown fields and unsafe files are rejected.
Normal append refuses corrupted history; an explicit clear can reset it.

`AlertStore` sends history commands on a serial utility queue. Reads merge with
already-arrived events by UUID. Clear removes only IDs present when requested,
so a later live event survives. A normal quit stops monitoring and gives queued
writes up to seven seconds to finish. The archive cannot guarantee the last
in-flight event survives a crash or forced quit. Demo mode isolates the archive
in its temporary directory and removes it on normal exit.

`openLogDirectory` validates every ancestor with `Lstat`, opens the selected leaf
with `os.OpenRoot`, and compares leaf/ancestor identities before any contents are
read. Ancestors need traversal permission, not directory-listing permission.
Regression tests exercise a search-only parent plus symlink exclusions. Keep
these checks when changing scoped access; do not solve folder errors by granting
broad disk access or weakening the maintenance model sandbox.

The privacy shortcut uses the macOS Files & Folders URL route, falling back to
the Privacy & Security pane if opening fails. OS-version routing and grants are
verified in the native UI, not inferred from the return value of `open`.

## CLI preview boundary

`op-preview` is a user-run, macOS-only helper, absent from MCP and refused when
`MAVKA_COMPONENT=model`. Discovery uses `/usr/bin/pgrep -x -u UID op`, followed by
fixed `/bin/ps` UID/executable/start-time checks for at most eight PIDs. Shell
commands are never constructed. Discovery/identity stdout is bounded to 4/2 KiB;
stderr is discarded. The scan uses a two-second context; the GUI also enforces
its five-second helper termination and one-second kill fallback.

`readOPArgv` uses only `CTL_KERN/KERN_PROCARGS2/PID` (read, no new value). A size
query and 64 KiB cap precede decoding; a full/truncated response is rejected.
The decoder skips the executable-path padding and consumes exactly `argc`
NUL-terminated arguments, at most 256 arguments and 8 KiB per argument. Empty
arguments and embedded spaces stay distinct. The kernel block may contain
trailing environment bytes on macOS; these are not decoded or used and the raw
buffer is cleared before return. Secret-bearing arguments can still exist briefly
in helper memory. No claim of secure erasure of all Go allocations is made.

`op_selectors.go` parses exact argv. Its command/flag allowlist covers `item get`,
`item list`/`ls`, `read` and `document get`, including global value-taking flags
whose values are always discarded. Unknown/malformed options, conflicting output
modes, duplicate vault selectors, extra operands, controls/bidi formatting and
assignment-shaped metadata fail closed. Supported `--fields` input uses CSV
parsing, at most 16 fields. Reference query values and item sharing links are
never emitted. Unsupported mutation/nested commands remain generic summaries.
Each target has a 1 KiB text cap; the entire response is bounded to 64 KiB in the
app. Do not parse flattened `ps args` or add an unsafe fallback when sysctl fails.

UID/executable/start-time checks bracket argument reads; these reduce races but
are not proof of authenticity. Process names/arguments can be spoofed, PIDs reused,
and the data may change after observation. Names/IDs are not resolved through
1Password. The parser describes requested output selectors, not the scope of an
underlying SDK/item fetch or session grant. No command result, stdin or template
is read, and no selector metadata enters events/notifications. Polling runs only
while monitoring with `processPreview` enabled; demo mode disables it. Generation
checks discard stale callbacks, and pause/quit clears the preview.

Fixture coverage includes exact argument boundaries, empty/spaced/Unicode names,
selector grammar, omitted/piped targets, escaped references, credential-bearing
options, assignments, unknown flags, malformed/truncated blocks, environment
exclusion and output bounds. A bounded synthetic child verifies the real macOS
sysctl format without invoking 1Password. Format references: [Apple’s sysctl
implementation](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/kern/kern_sysctl.c),
[CLI item syntax](https://www.1password.dev/cli/reference/management-commands/item),
and [secret references](https://www.1password.dev/cli/secret-reference-syntax).

Notification sends fetch current OS permission each time. Every normal match
records a status; a one-second Notification Center lookup is only a receipt,
not proof of banner presentation. The app does not infer Focus/sharing settings
from this API. Legacy CLI labels are annotated in presentation without rewriting
or deleting archived evidence.

## Safe test workflow

```sh
go test ./internal/app -run 'TestAlert' -count=1
open -n "$PWD/bin/mavka-maint.app" --args --demo
```

Quit any existing app first; single-instance behavior otherwise activates it.
Demo mode creates private synthetic logs and a temporary rules file, suppresses
automatic real notifications, and removes its files on normal quit. The Rules
panel shows the exact canonical rules path. Use that temporary directory as
`MAVKA_ALERTS_HOME` for CLI tests; normal native launches ignore this override.
Test valid reloads, malformed JSON with retained matching, recovery, UI-to-file
saves, and quit cleanup. Never use real 1Password logs or live host repair targets
as fixtures. macOS `/tmp` and `/var` are symlinks; canonicalize temporary paths.

Go tests cover parser/default behavior, migration, stale saves, invalid edit
preservation, private modes, symlink/hard-link rejection, bounded input, matching,
rotation/truncation, and parent disconnection. Native UI behavior still needs
an installed-app smoke check. See [ACCEPTANCE_SUITE.md](ACCEPTANCE_SUITE.md) for
separate VM requirements before running model/repair acceptance tests.

## Repository hygiene and releases

Keep `bin/`, `.runtime/`, `reports/` contents, model weights, runtime logs, private
settings/bookmarks, session records, repair journals/backups, and generated
fixtures out of Git. Build icon intermediates use a temporary directory and are
removed automatically. Do not delete reused caches or diagnostic evidence as
routine cleanup. Check the staged file list and secret-like strings before push.

Update the CLI version in `internal/app/config.go`, its manifest in
`config/versions.json`, and the app version/build in `macos/Info.plist`. The native
About panel/footer read the bundle version. Run the checks above, verify the
installed bundle, and report limitations honestly. A local ad-hoc signature is
not Developer ID signing or notarization. A public source repository is not a
signed release or a licence grant; choose a licence explicitly before adding one.
