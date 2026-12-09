package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func logFixtureDirectory(t *testing.T) string {
	t.Helper()
	// macOS's usual temporary path has a /var -> /private/var ancestor.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLogMetadataObservesAppendTruncateRotationAndRemoval(t *testing.T) {
	dir := logFixtureDirectory(t)
	path := filepath.Join(dir, "1Password_rCURRENT.log")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	previous, err := snapshotLogMetadata(dir)
	if err != nil || len(previous) != 1 {
		t.Fatalf("initial snapshot: %v, %v", previous, err)
	}
	again, err := snapshotLogMetadata(dir)
	if err != nil || logMetadataChanged(previous, again) {
		t.Fatalf("unchanged snapshot: %v", err)
	}
	steps := []struct {
		name string
		act  func() error
	}{
		{"append", func() error { return os.WriteFile(path, []byte("fixture with another entry"), 0600) }},
		{"truncate", func() error { return os.Truncate(path, 0) }},
		{"replace same size and mtime", func() error {
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			if err := os.Rename(path, filepath.Join(dir, "retired.txt")); err != nil {
				return err
			}
			if err := os.WriteFile(path, nil, 0600); err != nil {
				return err
			}
			return os.Chtimes(path, info.ModTime(), info.ModTime())
		}},
		{"rotate", func() error { return os.Rename(path, filepath.Join(dir, "1Password_previous.log")) }},
		{"remove", func() error { return os.Remove(filepath.Join(dir, "1Password_previous.log")) }},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			if err := step.act(); err != nil {
				t.Fatal(err)
			}
			current, err := snapshotLogMetadata(dir)
			if err != nil || !logMetadataChanged(previous, current) {
				t.Fatalf("missed change: %v", err)
			}
			previous = current
		})
	}
}

func TestLogMetadataDoesNotReadContentsOrFollowLinks(t *testing.T) {
	dir := logFixtureDirectory(t)
	outside := logFixtureDirectory(t)
	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("fixture-private-value"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unreadable.log"), []byte("untrusted fixture text"), 0000); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "link.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(secret, filepath.Join(dir, "hardlink.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "directory.log"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.log"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"database.sqlite", ".hidden.log"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	m, err := snapshotLogMetadata(dir)
	if err != nil || len(m) != 1 || m["unreadable.log"].Size == 0 {
		t.Fatalf("expected only metadata of the unreadable log: %v, %v", m, err)
	}
	data, err := os.ReadFile(secret)
	if err != nil || string(data) != "fixture-private-value" {
		t.Fatal("outside fixture was modified")
	}
	link := filepath.Join(logFixtureDirectory(t), "linked-parent")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotLogMetadata(link); err == nil {
		t.Fatal("followed a symlink scope")
	}
	if _, err := snapshotLogMetadata(filepath.Join(link, "directory.log")); err == nil {
		t.Fatal("followed a symlink ancestor")
	}
}

func TestLogMetadataEntryLimit(t *testing.T) {
	dir := logFixtureDirectory(t)
	for n := 0; n <= logWatchEntryLimit; n++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d.log", n)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := snapshotLogMetadata(dir); err == nil || !strings.Contains(err.Error(), "200-entry") {
		t.Fatalf("expected bounded scan, got %v", err)
	}
}

func TestLogWatcherGroupsChangesWithoutReplayingHistory(t *testing.T) {
	// Includes an untrusted name to verify it never becomes alert text.
	name := "do not reveal fixture secrets.log"
	initial := logMetadata{name: {Size: 1}}
	sizes := []int64{1, 2, 3, 4, 4, 4}
	seconds := []int{2, 4, 6, 8, 34, 64}
	start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	ticks := make(chan time.Time, len(seconds))
	for _, second := range seconds {
		ticks <- start.Add(time.Duration(second) * time.Second)
	}
	close(ticks)
	scans, alerts := 0, 0
	scan := func() (logMetadata, error) {
		state := logMetadata{name: {Size: sizes[scans]}}
		scans++
		return state, nil
	}
	notify := func(context.Context) error {
		alerts++
		if (alerts == 1 && scans != 2) || (alerts == 2 && scans != 5) {
			t.Fatalf("unexpected notification timing: alerts=%d scans=%d", alerts, scans)
		}
		return nil
	}
	var output bytes.Buffer
	if err := watchLogMetadata(context.Background(), initial, scan, ticks, notify, &output); err != nil {
		t.Fatal(err)
	}
	if alerts != 2 || strings.Contains(output.String(), name) || strings.Count(output.String(), "credential access is unconfirmed") != 2 {
		t.Fatalf("unexpected notifications: %d, %q", alerts, output.String())
	}
}

func TestLogWatcherStopsOnCancelAndFailures(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := watchLogMetadata(ctx, nil, func() (logMetadata, error) {
			t.Fatal("scanned after cancellation")
			return nil, nil
		}, make(chan time.Time), func(context.Context) error {
			t.Fatal("notified after cancellation")
			return nil
		}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
	})
	for _, phase := range []string{"scan", "notify"} {
		t.Run(phase, func(t *testing.T) {
			failure := errors.New("fixture " + phase + " failed")
			ticks := make(chan time.Time, 1)
			ticks <- time.Now()
			scan := func() (logMetadata, error) {
				if phase == "scan" {
					return nil, failure
				}
				return logMetadata{"test.log": {Size: 1}}, nil
			}
			err := watchLogMetadata(context.Background(), nil, scan, ticks, func(context.Context) error {
				if phase == "scan" {
					t.Fatal("notified despite scan failure")
				}
				return failure
			}, io.Discard)
			if !errors.Is(err, failure) {
				t.Fatalf("failure not propagated: %v", err)
			}
		})
	}
}

func TestSelectedLogFolderDoesNotRequireReadingParent(t *testing.T) {
	parent := filepath.Join(logFixtureDirectory(t), "search-only")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	scope := filepath.Join(parent, "logs")
	if err := os.Mkdir(scope, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, "fixture.log"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0100); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(parent, 0700)
	snapshot, err := snapshotLogMetadata(scope)
	if err != nil || len(snapshot) != 1 {
		t.Fatalf("selected folder with search-only parent: %v %v", snapshot, err)
	}
}
