package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const logWatchEntryLimit = 200

const onePasswordWatchHelp = `Usage: mavka-maint watch-1password [options]

Watch the current user's standard 1Password diagnostic logs on macOS.
Checks .log file metadata every 2 seconds; never opens log contents or vaults.
Notifies on creation, size/mtime/identity changes, and removal, grouping alerts
to at most one every 30 seconds. Existing files do not trigger a startup alert.
Log changes do not establish which credentials were accessed, or by which app.

  --duration 1h          Stop after this duration (1s to 24h); Ctrl-C stops sooner
  --check                Check directory access without watching or notifying
  --test-notification    Send one clearly labelled test; do not inspect logs
  --terminal-only        Print alerts without requesting macOS notifications

No model, network, saved history, login item, or background service is started.
Notification visibility depends on macOS notification settings and Focus.
`

func watchOnePasswordCLI(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("watch-1password", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), onePasswordWatchHelp) }
	duration := fs.Duration("duration", time.Hour, "monitoring duration (1s to 24h)")
	check := fs.Bool("check", false, "check log-directory access only")
	test := fs.Bool("test-notification", false, "send a test notification only")
	terminalOnly := fs.Bool("terminal-only", false, "print alerts without notifications")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 || *duration < time.Second || *duration > 24*time.Hour {
		return errors.New("watch-1password takes only options; --duration must be between 1s and 24h")
	}
	if *test && (*check || *terminalOnly) {
		return errors.New("--test-notification cannot be combined with --check or --terminal-only")
	}
	if runtime.GOOS != "darwin" {
		return errors.New("watch-1password currently supports macOS only")
	}
	if os.Getenv("MAVKA_COMPONENT") == "model" {
		return errors.New("watch-1password is a user-run CLI command, not a model tool")
	}
	if *test {
		if err := notifyOnePassword(ctx, true); err != nil {
			return err
		}
		fmt.Println("Test notification submitted to macOS; visible delivery is not confirmed.")
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	scope := filepath.Join(home, "Library/Group Containers/2BUA8C4S2C.com.1password/Library/Application Support/1Password/Data/logs")
	scan := func() (logMetadata, error) {
		m, err := snapshotLogMetadata(scope)
		if err != nil {
			return nil, fmt.Errorf("cannot inspect 1Password log-directory metadata: %w; if macOS denies access, authorize the app running this command before retrying", err)
		}
		return m, nil
	}
	initial, err := scan()
	if err != nil {
		return err
	}
	fmt.Printf("1Password log directory: %s\nRegular .log files: %d (contents not read).\n", scope, len(initial))
	if *check {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, *duration)
	defer cancel()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	notify := func(ctx context.Context) error {
		if *terminalOnly {
			return nil
		}
		return notifyOnePassword(ctx, false)
	}
	fmt.Printf("Watching for %s; Ctrl-C stops. Changes do not prove credential access.\n", *duration)
	err = watchLogMetadata(ctx, initial, scan, ticker.C, notify, os.Stdout)
	if err == nil {
		fmt.Println("mavka-maint log watcher stopped.")
	}
	return err
}

// Validate ancestor identities without opening each directory for reading. A
// folder-picker grant may permit the selected logs while its parents remain
// search-only. No contents are read until the opened leaf and ancestors agree.
func openLogDirectory(scope string) (*os.Root, error) {
	if !filepath.IsAbs(scope) || filepath.Clean(scope) == "/" {
		return nil, errors.New("expected a specific absolute log directory")
	}
	var paths []string
	var before []os.FileInfo
	current := "/"
	for _, part := range strings.Split(strings.TrimPrefix(filepath.Clean(scope), "/"), "/") {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("symlinks and non-directory path components are excluded")
		}
		paths = append(paths, current)
		before = append(before, info)
	}
	root, err := os.OpenRoot(filepath.Clean(scope))
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(before[len(before)-1], opened) {
		root.Close()
		return nil, errors.New("log directory identity changed while opening")
	}
	for i, path := range paths {
		after, err := os.Lstat(path)
		if err != nil || !after.IsDir() || !os.SameFile(before[i], after) {
			root.Close()
			return nil, errors.New("log directory ancestor changed while opening")
		}
	}
	return root, nil
}

type logMetadata map[string]fileState

func snapshotLogMetadata(scope string) (logMetadata, error) {
	root, err := openLogDirectory(scope)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(logWatchEntryLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > logWatchEntryLimit {
		return nil, errors.New("log directory exceeds the 200-entry inspection limit")
	}
	result := make(logMetadata)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		// Lstat only: no log file is opened, followed, or read, even if it is
		// replaced during the scan. No file names or contents go to notifications.
		info, err := root.Lstat(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue // Log rotation during this scan; pick it up on the next one.
		}
		if err != nil {
			return nil, err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Getuid()) {
			continue
		}
		state, err := stateOf(info)
		if err != nil {
			return nil, err
		}
		result[entry.Name()] = state
	}
	return result, nil
}

func logMetadataChanged(before, after logMetadata) bool {
	if len(before) != len(after) {
		return true
	}
	for name, state := range before {
		if other, ok := after[name]; !ok || !state.matches(other) {
			return true
		}
	}
	return false
}

func watchLogMetadata(ctx context.Context, previous logMetadata, scan func() (logMetadata, error), ticks <-chan time.Time, notify func(context.Context) error, output io.Writer) error {
	var lastAlert time.Time
	pending := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case now, ok := <-ticks:
			if !ok || ctx.Err() != nil {
				return nil
			}
			current, err := scan()
			if err != nil {
				return err // No silent continuation after access is lost.
			}
			pending = pending || logMetadataChanged(previous, current)
			previous = current
			if pending && (lastAlert.IsZero() || now.Sub(lastAlert) >= 30*time.Second) {
				fmt.Fprintf(output, "%s  1Password diagnostic log changes observed; credential access is unconfirmed.\n", now.Format(time.RFC3339))
				if err := notify(ctx); err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return err
				}
				lastAlert, pending = now, false
			}
		}
	}
}

func notifyOnePassword(ctx context.Context, test bool) error {
	// Fixed scripts only. Never interpolate inspected text or file paths.
	script := `display notification "Diagnostic log files changed. Credential access is unconfirmed." with title "mavka-maint" subtitle "1Password log activity"`
	if test {
		script = `display notification "Test only. No 1Password data was accessed." with title "mavka-maint" subtitle "Notification test"`
	}
	output, err := command(ctx, "/usr/bin/osascript", "-e", script)
	if err != nil {
		return fmt.Errorf("macOS notification request failed: %w (%s); use --terminal-only for console alerts", err, strings.TrimSpace(output))
	}
	return nil
}
