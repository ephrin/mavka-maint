# mavka-maint for macOS

The native app is installed at `~/Applications/mavka-maint.app`. Its own Go
watcher is bundled inside; no checkout, running model, terminal, network service,
package download, or hosted login is needed during use. It has both a Dock icon
and a menu bar shield icon. Closing the window leaves it in the menu bar;
**Pause monitoring** stops reading files and **Quit mavka-maint** stops the app
and its child watcher.

## Setup

1. Open the app and select **Choose folder…**. Select a specific application log
   folder. For 1Password, use:
   `~/Library/Group Containers/2BUA8C4S2C.com.1password/Library/Application Support/1Password/Data/logs`.
   In the folder picker, Command-Shift-G lets you paste that path. macOS controls
   access to protected application data; the app never changes permissions or
   bypasses a denied request. Select diagnostic logs, never the vault/database.
2. Select **Enable…** beside notifications and allow the macOS notification
   request. **Send test** submits a clearly labelled notification. If banners
   are disabled, use **Settings → System settings…** and allow notifications
   for **mavka-maint**. Focus and system notification settings still apply.
3. Review **Rules**, then select **Start monitoring**. There is no history replay.

## Events come first

Opening the app, reopening its window, or choosing **Open events** in the menu
bar shows **Events**. Newest entries appear first with the rule name, severity,
full date/time, source label and match count. Search and severity filters help
find missed alerts. Notification filtering does not remove events from this list.
Monitoring failures also appear here so gaps do not silently look like inactivity.

The last 500 summaries are saved locally, with a 1 MiB archive limit. Saving is
serialized and atomic; the app waits briefly for queued writes on normal quit.
An abrupt crash, forced quit or storage error can lose unsaved events. Save/load
errors are shown in Events rather than silently replacing an unreadable archive.
**Clear history…** asks for confirmation and clears the saved summaries without
changing rules or monitoring. No raw log lines or returned 1Password item data
are stored in this archive. User-defined rule names should not contain secrets.

## Folder permission recovery

If access fails, **Open Privacy Settings** opens macOS **Privacy & Security →
Files & Folders**. This shortcut is also in the app's Settings. Review the app's
access yourself, return to mavka-maint, then select **Retry monitoring**.
**Choose folder again…** lets you renew access to the specific diagnostic log
folder. The app cannot toggle macOS permissions or grant itself access.

The watcher opens the selected directory directly after checking ancestor
identities and excluding symlinks. It does not require read access to parent
directories merely to monitor a selected child. A log-folder grant is preferred
over broader disk permissions. See Apple's [file-access guidance](https://support.apple.com/en-nz/guide/security/secddd1d86a6/web).

## Rules and levels

The requested starter rules are case-insensitive:

| Pattern | Mode | Level |
| --- | --- | --- |
| `cli\|authorization` | Go / RE2 regex | Info |
| `denied\|error` | Go / RE2 regex | Warning |
| `export` | Contains text | Critical |

Every enabled rule is evaluated independently. Add names and patterns with
**Add rule**, change the matching mode/level/case behavior with **Edit**, and
try sample text with **Test rules**. Regular expressions use Go's RE2 syntax;
lookbehind and backreferences are not supported. No shell command is executed.
Use event labels or names, not passwords, tokens, or other secret values.

Repeated matches are grouped per rule (30 seconds by default, configurable).
One rule's cooldown does not suppress a different Critical rule. Critical adds a
Dock badge; Warning and Critical may play the standard notification sound.
**Notify from level** filters banners without hiding matches from Events.
These are application severity levels, not Apple's entitlement-protected
Critical Alerts; they do not bypass Focus or Do Not Disturb.

Saving, enabling, deleting, or changing a rule restarts monitoring at the current
end of the logs. Paused or stopped periods are not replayed. Changes to a folder
require starting again. Matching a word such as `export` does not establish that
an export succeeded. 1Password diagnostic logs are not a complete item/field
access audit and cannot prove which secret values an application received.

Rules and notification preferences can also be edited without the UI using
`rules.json` or the `mavka-maint alerts` commands. Changes reload within about
two seconds; invalid edits leave the last valid configuration active. See
[file configuration and AI workflow](ALERT_RULES.md).

## Startup and storage

**Open mavka-maint at login** uses Apple's login-item API and is off by default.
If macOS requests approval, the app links to Login Items. **Resume monitoring
when the app opens** is a separate, initially disabled setting. Both must be
enabled for monitoring after login. The Go helper has a 24-hour lifetime;
the app renews it while monitoring is active. Restarting establishes a new EOF
baseline, so lines arriving during that transition can be missed.

Alert rules and notification preferences are stored in
`~/Library/Application Support/mavka-maint/rules.json`. Other settings and the
folder bookmark (plus a cache of accepted preferences) are stored in
`~/Library/Application Support/mavka-maint/settings.json`, with owner-only file
and directory permissions. The event list retains at most 500 summaries in
private `events.json` beside the settings. It survives closing the window and
quitting/reopening the app. Raw lines, samples entered in the rule tester, and
matched secret values are not saved. macOS may retain delivered notifications,
which contain only the user-defined rule name, level and match count. Rule names
should therefore also avoid secret values.

## Inspection limits

Only the selected directory's own regular `.log` files are inspected; there is
no recursion. Hidden names, known credential filenames, symlinks, hard links,
foreign-owned files, special files, and database formats are excluded. Directory
ancestors cannot be symlinks. Access loss or more than 200 directory entries
stops monitoring visibly. No model or model tool is involved.

The helper checks once per second and reads at most 256 KiB per check, shared
across files so a busy file cannot starve others. Heavy traffic can delay alerts.
Lines are matched after a newline, with at most 32 KiB per line; oversized or
binary lines are skipped with a notice. File rotation and truncation are handled,
but polling can miss files created and deleted between checks, truncated data,
and same-size in-place rewrites. A replacement file may contain old records
that appear as new input. This is a best-effort diagnostic monitor, not a
tamper-resistant audit system.

The UI never receives raw lines. The Go child returns fixed JSON status messages,
rule IDs, levels and counts. Each configuration is at most 128 KiB, with at most
50 rules and 256 bytes per pattern. EOF on the parent's control pipe also stops
the watcher if the UI exits unexpectedly. Existing maintenance/model sandbox
and repair approval boundaries remain unchanged; the alert backend is not an
MCP tool and cannot apply repairs.

## Build and uninstall

`make mac-app` creates `bin/mavka-maint.app`; `make install-app` also installs it.
Build requirements are the already installed Go and Apple command-line tools.
No full Xcode installation is needed. The build targets the current CPU and
macOS 13 or newer. This local build uses ad-hoc signing, not a Developer ID or
Apple notarization; distributing it to other Macs requires a separate signing
and release process. Login-item registration may require system approval.

Quit the app, then run `make uninstall-app`. It verifies the bundle identity,
unregisters its own login item, and removes only `mavka-maint.app`. Private
settings are retained; delete the above app-support folder separately if desired.
The existing CLI, llama.cpp runtime, model, repair backups and other applications
are not removed. Installation refuses to overwrite an unrelated application.

For development only, opening the app with `--args --demo` selects private
temporary synthetic logs and a temporary rules file. It does not open the
real 1Password logs, persist demo settings, or automatically send notifications.
Temporary demo files are removed on normal quit.
