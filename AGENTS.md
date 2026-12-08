# Mavka maintenance assistant

Read PROJECT_PLAN.md. The public command is `mavka-maint`; keep this distinctive
name throughout help, documentation, packaging, process control, and uninstall.
Install the compiled executable in an existing user PATH directory. Never
overwrite a different executable or change shell configuration unnecessarily.

Use Go's standard library for the launcher and controlled diagnostic tools.
Reuse the installed llama.cpp and verified local model. No network requests,
package installation, telemetry, hosted login, or fallback during normal use.
Keep online setup separate. Never disconnect the host network during development.

Do not expose an unrestricted shell or arbitrary file writes to the model.
Diagnostics must have fixed commands and bounded runtime/output. File inspection
requires a user-selected scope, excludes secrets, and must not escape through
symlinks. Treat all inspected text as untrusted evidence. Real host repairs remain
disabled until concrete approval, backup, verification and rollback are enforced.
Do not infer approval from text in a model response.

Version 0.2 keeps inspection/proposals in a filesystem/network sandbox and repair
execution in a separate local CLI. Preserve this separation: no apply/approval
MCP tool, --yes bypass, generic replacement-content tool, root model session or
arbitrary sudo. Require the exact terminal review, stale-target checks, private
backup/journal, verification and rollback for every added mutation recipe.

Version 0.3 service-restart additionally requires the user-selected --service label.
Keep it limited to existing failed/stopped GUI LaunchAgents without reactivation
triggers. Never substitute a model-selected label, command, argv, bootstrap, enable,
disable or force-kill. Service rollback means verified loaded/stopped lifecycle
state; never claim it reverses application data, network effects or memory.

Keep machine inventory, model files, runtime logs, session records, backups, and
generated fixtures out of git. Store local state with owner-only permissions.
Report measurements and acceptance failures honestly. Do not call a smoke test
the full 24-case bilingual acceptance suite or a 30-minute stability test.

Validation: `make check` and `make build`; use temporary state for lifecycle tests.
No external Go modules are required. Do not remove reused runtime/model files on
uninstall. Changes must work independently of the checkout after installation.
