# Configure alerts from a file

The app's authoritative rules file is:

```text
~/Library/Application Support/mavka-maint/rules.json
```

Edit it directly with a text editor or an AI assistant. While open, the app checks
it every two seconds, validates changes, and refreshes the UI automatically.
Rules and notification preferences edited in the UI also save to this file.
The app does not need to be restarted. It migrates your existing rules and
notification preferences on the first launch of v0.4.1, only if the file is absent.

An invalid, missing, or unreadable file leaves the last valid configuration
active and displays an error in **Rules** and **Settings**. If the file is invalid
when the app starts, monitoring waits for a valid file. It never silently replaces
an invalid file with defaults. Fix the file or apply a validated replacement.

## Terminal and AI workflow

The installed `mavka-maint` CLI works without opening the UI or starting a model:

```sh
mavka-maint alerts path
mavka-maint alerts show
mavka-maint alerts validate
mavka-maint alerts test --text 'CLI authorization denied'
```

To prepare a change without affecting active rules, save a candidate JSON file,
then validate, test, and apply it:

```sh
mavka-maint alerts validate --file /absolute/path/candidate.json
mavka-maint alerts test --file /absolute/path/candidate.json --text 'export requested'
mavka-maint alerts apply --file /absolute/path/candidate.json
```

`validate` and `apply` also accept `--stdin`. `apply` validates first and saves
atomically with mode `600`; errors leave the installed file untouched. Candidate
files must be your own regular single-link files, not writable by other users.
Neither candidate paths nor the installed path may traverse symlinks. On macOS,
use canonical `/private/tmp/...` paths instead of `/tmp/...`, or pipe JSON to stdin.

For concurrent editing, `mavka-maint alerts read` returns `{revision, config}`.
Keep that revision while editing `config`, then use
`mavka-maint alerts apply --file /absolute/path/candidate.json --expect-revision HASH`.
A changed revision refuses the save. The app's UI uses this check too. Saves
coordinate through a local lock and check again before atomic replacement;
ordinary text editors do not share the lock, so avoid simultaneous writes.
`validate --json` prints a normalized document with defaults filled in.

Example instruction for an AI assistant:

> Read my current configuration with `mavka-maint alerts read`. Preserve existing
> rules and notification preferences. Add a case-insensitive Warning rule named
> “SSH agent” for text “ssh agent”. Validate the candidate and test it on synthetic
> text, then apply it with the original revision. Do not inspect real logs or
> change the selected folder or macOS permissions.

The CLI changes only the app's fixed rules file. These commands are not exposed
through the maintenance model's MCP tools. They do not run a model, execute
commands from JSON, read diagnostic logs, or request network access.

## Format

A complete starter configuration is in
[`config/alerts.example.json`](../config/alerts.example.json).
A minimal valid configuration is:

```json
{
  "version": 1,
  "rules": [
    {
      "id": "ssh-agent",
      "name": "SSH agent",
      "pattern": "ssh agent",
      "level": "warning"
    }
  ]
}
```

| Field | Meaning / default |
| --- | --- |
| `version` | Required; currently `1` |
| `rules` | Required array, maximum 50; `[]` disables all matching |
| `processPreview` | Inspect your running `op` processes while monitoring; default `false`; live vault/item/field selectors for supported reads, secret-bearing values hidden; not saved |
| `includeBrowserHelper` | Also inspect `.log` files directly inside the selected folder’s `BrowserHelper` child; default `false` |
| `cooldownSeconds` | Integer from 5 to 3600; default `30`, separately applied per rule |
| `notifications.enabled` | Whether matches request banners; default `true` |
| `notifications.minimumLevel` | `info`, `warning`, or `critical`; default `info` |
| `notifications.sound` | Sound for Warning/Critical; default `true` |
| Rule `id` | Required, unique, 1–64 ASCII letters/digits/hyphens; keep stable when editing |
| Rule `name` | Required, nonblank, maximum 160 UTF-8 bytes; shown in notifications |
| Rule `pattern` | Required, nonblank, maximum 256 UTF-8 bytes |
| Rule `mode` | `contains` (default) or `regex` (Go / RE2 syntax) |
| Rule `level` | `info` (default), `warning`, or `critical` |
| Rule `enabled` | Default `true` |
| Rule `caseSensitive` | Default `false` |

All enabled rules are evaluated independently. Every rule, including disabled
ones, must be valid. Regex lookbehind and backreferences are unsupported. JSON
strings need double escaping: use `"\\bexport\\b"` for a word-boundary regex.
Unknown fields, duplicate properties, null values, comments, and trailing commas
are rejected. The file must be at most 128 KiB. Optional properties can be omitted;
`false` is preserved and is distinct from omission.

Rules match event text and labels. Do not use actual passwords or tokens as
patterns or names. Test output contains matching rule IDs/names/levels, never the
sample text. Severity does not bypass macOS Focus or notification permissions.

## Reload behavior and scope

Changes to matching rules, cooldown, or `includeBrowserHelper` restart the watcher from the current end
of each log file. There is no replay; lines written during that brief transition
can be missed. Notification-only edits do not restart the watcher. If monitoring
was active, disabling all rules pauses it, and enabling a rule resumes it. A
manual pause stays paused when the file changes.

Keep `rules.json` private (`chmod 600`) and its containing directory owner-only
(`chmod 700`). UI changes are not saved over newer external edits; reopen the
rule editor after a conflict. Polling may miss intermediate edits between checks.
The app must be running to monitor logs and send notifications; CLI commands can
configure it while closed, and the next launch loads the file.

Folder selection, its access bookmark, and resume-on-launch remain in the private
`settings.json` file. This also caches the last accepted alert preferences, but
`rules.json` takes precedence. Do not edit the cache to configure rules. macOS
notification access and login-item registration remain controlled by the OS and
app setup. The optional helper scope stays within the selected folder. It cannot choose a different path or grant OS access. `processPreview` controls a separate bounded read-only process inspection; neither setting executes an `op` command.

Development tests can point the CLI at a private existing parent directory with
`MAVKA_ALERTS_HOME=/absolute/private/test-directory`. Normal app launches ignore
this environment override. Demo mode uses its own temporary rules file and logs,
which are removed on quit.

## 1Password request monitoring

For the selected 1Password `logs` directory, set `includeBrowserHelper` and
`processPreview` to `true` to enable helper markers and live request summaries.
Use a regex pattern `"\\b(cli|authorization)\\b"` for whole-word mentions;
`cli` by itself also matches `client`. To match only the observed request marker,
use a contains rule for `CLI Request received - validating session type and process identifier`.
Neither pattern establishes that access was granted. See [request details and
notification troubleshooting](MAC_APP.md#request-details-before-and-after-approval).
