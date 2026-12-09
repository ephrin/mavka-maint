# Progress — updated 9 December 2026

The requested distinctive executable is `mavka-maint`, compiled for Apple Silicon
and installed on the user's existing PATH. Fresh login-shell resolution was tested.

- Inventory/scaffold: done. Machine-specific inventory is excluded from git at
  `reports/inventory.json`. No unrelated user settings were edited.
- Local model baseline: reused llama.cpp and the existing Qwen3.5-9B Q4_K_M file;
  matched its SHA-256 to the published artifact. Startup, health and bilingual
  inference tested. Exact versions are recorded.
- Diagnostic agent: implemented fixed read-only macOS tools, scoped file access,
  local reference notes, call limits and cancellation. Qwen's core-tool allowlist
  alone left additional tools registered; minimal mode plus a pinned complete
  built-in deny list was required. Tests verify the advertised tool set.
- Supervised repairs (v0.2): four fixed file recipes with a separate native
  terminal approval gate, original-state capture, exact verification and rollback.
  The model receives only inspect and propose_repair. User-service/process/port,
  DNS/routes/proxy, security-status and configuration-format diagnostics added.
  Root, arbitrary commands/edits, removal and network mutation remain
  unavailable. See SECURITY.md for enforced boundaries and residual risks.
- User-service management (v0.3): explicitly selected failed/stopped GUI LaunchAgent
  restart, native terminal approval, private plist/state backup, five-second PID
  verification and reviewed return-to-stopped rollback. Automatic reactivation,
  running-service replacement and other launchd changes remain unsupported.
  Application side effects cannot be reversed. See SERVICES.md and EVALUATION.md.
- Offline/bilingual acceptance: see EVALUATION.md. Per-process egress blocking
  preserves this chat and the laptop's network connection. Full release acceptance
  must not be inferred from diagnostic smoke tests.
- Linux: embedded separate notes only; live operation remains unverified.

Online preparation added only a pinned Qwen Code cache and npm dependencies.
No model download, subscription, new hardware, administrator command, network
configuration change or persistent background service was needed.
The v0.2 extension reused those dependencies with no installation or download.

## 7 December 2026 — 1Password log-change notifications

Added the standalone `mavka-maint watch-1password` command. It polls metadata
in the user's fixed 1Password diagnostic log directory, requests native macOS
notifications, groups bursts, and exits on cancellation or its duration limit.
It never opens log contents, accesses vault data, invokes the model, or registers
an MCP tool. It installs no persistent service and saves no watcher history.

`make check` (vet and tests) and `make build` passed. Temporary fixtures verified
append/truncate/rotation/removal detection, no startup replay, alert grouping,
cancellation, scan/notification failure handling, entry limits, and exclusion of
symlink/hard-linked/special files. The installed command's help and duration
validation were checked outside the checkout. macOS accepted a labelled test
notification request; visible banner delivery has not been confirmed.

Live monitoring has not been started: macOS denied this chat's earlier attempt
to inspect the 1Password data directory. The user must authorize folder access
for the launching app before live verification. Log changes are not evidence of
specific credential accesses. These checks do not constitute the project's
24-case bilingual acceptance suite or 30-minute stability test.

## 8 December 2026 — Native macOS alert app (v0.4)

Built and installed `mavka-maint.app` with native SwiftUI/AppKit setup, a custom
Dock icon, menu bar controls, UserNotifications integration, rule editing and
testing, per-level notification filtering, per-rule grouping, session activity,
and opt-in login/resume settings. The app bundles the Go matcher and operates
independently of the checkout, installed CLI, and model runtime. See MAC_APP.md.

The user-selected starter patterns are `cli|authorization` (Info), `denied|error`
(Warning), and `export` (Critical). The Go matcher reads bounded new log lines
only and emits rule IDs/counts; it never sends raw lines to the UI or model.
Settings are private and activity is memory-only. A closed parent pipe cancels
the helper. The existing metadata-only CLI watcher remains available.

Validation completed:

- `make check` and `make build` passed; the final native build and strict bundle
  signature verification passed without compiler warnings.
- Temporary fixtures covered split lines, baseline/history exclusion, rotation,
  truncation, oversized/binary lines, secret filename/link exclusions, invalid
  patterns, absence of raw sample text in output, independent alert levels,
  and helper exit after parent disconnection.
- A temporary app installation's bundled matcher ran outside the checkout.
  Install and uninstall guards refused an unrelated application.
- Native UI inspection verified all three synthetic alert levels, pattern
  testing, invalid-regex validation, pause/resume, and the final setup screen.
  Quitting the demo left no app or watcher process. Native app notifications
  were enabled in macOS; the final app confirmed test delivery to Notification
  Center. On-screen banner visibility still follows system settings.
- The installed settings file and directory were checked for owner-only access.

Real 1Password log monitoring remains paused until the user selects its folder
in the app. Protected-data access, real-log event coverage, launch-at-login after
a reboot, and Developer ID/notarized distribution are unverified. No raw vault
data was accessed. These app tests are not the bilingual model acceptance suite
or the project's 30-minute stability test.

## 8 December 2026 — File configuration and source handover (v0.4.1)

Added authoritative private `rules.json`, two-second reload with last-valid
retention, CLI validation/sample testing/atomic apply, and revision checks for
UI saves. Existing preferences migrate without replacement; folder permissions
and model/repair boundaries remain separate. See [ALERT_RULES.md](ALERT_RULES.md)
for users and [DEVELOPMENT.md](DEVELOPMENT.md) for coders.

Removed the unused settings-restart parameter, avoided reapplying unchanged
configuration, sourced native version labels from the bundle, and made icon
intermediates self-cleaning. Demo files/processes and obsolete generated icon
files were removed. Reused runtimes, models, private reports and VM artifacts
remain local and ignored. The validation record is in [EVALUATION.md](EVALUATION.md).

## 9 December 2026 — Events first and live 1Password monitoring (v0.5)

The app now opens to Events, newest first, with date/time, source, severity,
counts, search and level filters. A private bounded archive keeps the latest
500 summaries across restarts; no raw lines or returned vault data are saved.
History errors are visible and clearing requires confirmation. User/developer
contracts are in MAC_APP.md and DEVELOPMENT.md.

Fixed selected-folder access by opening only the requested directory for reading
while checking all ancestor and leaf identities. A regression test covers a
search-only parent; symlink protections remain. After the folder was selected,
the installed app monitored 13 regular 1Password log files. A real `op item list`
authorization attempt generated two matches under the old CLI rule, retained
across restart. Subsequent inspection found these were signature-check lines
containing `client`, falsely matched by `cli`; they were not evidence of approval.
The first item-list attempt timed out. A later user-approved metadata listing
succeeded and was visible in 1Password’s native Developer → CLI → Activity.

Added Open Privacy Settings and Choose folder again actions. The shortcut was
verified to open macOS Privacy & Security → Files & Folders, with mavka-maint
listed. No system permission toggle or broader disk access was enabled by the
agent. The selected-folder grant was sufficient after the watcher fix.


## 9 December 2026 — Request evidence and pre-approval preview (v0.6)

Added explicit helper-log scope, allowlisted evidence extraction, expandable event
details, persisted notification receipts, and opt-in live own-user CLI process
summaries. Corrected starter word boundaries and labelled old ambiguous events.
Files remain configurable through the validated rules CLI. Default preview/helper
options are off; enabled in the user’s local configuration for this requested setup.

An installed-app check captured a CLI-request marker and its log timestamp from
BrowserHelper while the 1Password authorization dialog was pending, simultaneously
showing `op item list --format=json` in the live preview. No grant was performed
by the agent; the bounded diagnostic request was cancelled. The corresponding
notification was found in Notification Center. macOS allowed the app’s banners,
but global display-sharing notifications were off; no privacy toggle was changed.
Actual banner visibility and exact item/field reads are not established.


## 9 December 2026 — Vault, item and field preview (v0.6.1)

Replaced flattened process-command parsing with bounded macOS argv decoding.
Added strict supported-read-command parsing and live Vault/Item/Requested fields
rows, with explicit unknown/default/stdin and whole-item labels. Tokens, assignment
values, links, query values and unsupported arguments stay hidden; no target
metadata is archived or put in notifications. Updated user, configuration,
developer and security documentation with the exact scope and limitations.

Validated unit/negative cases, the actual kernel argument layout, required build
checks, and the installed app while a fictional item request was awaiting approval.
Cancelled the test, verified preview removal and archive exclusion, and left normal
log monitoring active. No secret fields were fetched for this verification.
