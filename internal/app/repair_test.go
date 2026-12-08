package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testRepairApp(t *testing.T) (*App, string) {
	t.Helper()
	base := t.TempDir()
	scope := filepath.Join(base, "scope")
	if err := os.Mkdir(scope, 0700); err != nil {
		t.Fatal(err)
	}
	a := &App{Home: base, State: filepath.Join(base, "state"), Data: filepath.Join(base, "data"), ConfigPath: filepath.Join(base, "config.json"), Config: Config{Port: 28173, Context: 8192}}
	if err := a.repairStorage(); err != nil {
		t.Fatal(err)
	}
	return a, scope
}
func approveFixture(ctx context.Context, preview, phrase string) error { return nil }
func assertTarget(t *testing.T, path string, want []byte, mode os.FileMode) {
	t.Helper()
	s, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if s.Mode().Perm() != mode {
		t.Fatalf("mode: got %04o want %04o", s.Mode().Perm(), mode)
	}
	if mode&0400 != 0 {
		b, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(b, want) {
			t.Fatalf("content mismatch %q %v", b, e)
		}
	}
}

func TestRepairApplyRollbackRecipes(t *testing.T) {
	for _, tc := range []struct {
		action, name          string
		before, after         []byte
		beforeMode, afterMode os.FileMode
	}{
		{"private-mode", "app.conf", []byte("setting=1\n"), []byte("setting=1\n"), 0666, 0600},
		{"owner-write", "app.conf", []byte("setting=1\n"), []byte("setting=1\n"), 0400, 0600},
		{"json-bom", "app.json", append([]byte{239, 187, 191}, []byte(`{"port":8765}`)...), []byte(`{"port":8765}`), 0640, 0640},
		{"normalize-crlf", "check.sh", []byte("#!/bin/sh\r\nprintf 'hello\\n'\r\n"), []byte("#!/bin/sh\nprintf 'hello\\n'\n"), 0700, 0700},
	} {
		t.Run(tc.action, func(t *testing.T) {
			a, scope := testRepairApp(t)
			target := filepath.Join(scope, tc.name)
			if e := os.WriteFile(target, tc.before, 0600); e != nil {
				t.Fatal(e)
			}
			os.Chmod(target, tc.beforeMode)
			p, _, e := a.proposeRepair(scope, tc.action, tc.name)
			if e != nil {
				t.Fatal(e)
			}
			assertTarget(t, target, tc.before, tc.beforeMode)
			if e = a.applyRepair(context.Background(), p.ID, approveFixture); e != nil {
				t.Fatal(e)
			}
			assertTarget(t, target, tc.after, tc.afterMode)
			var r repairRecord
			if e = a.readRepairJSON("records", p.ID, &r); e != nil || r.Status != "applied" {
				t.Fatal(r, e)
			}
			if contentAction(tc.action) {
				b, e := a.readBackup(p.ID)
				if e != nil || !bytes.Equal(b, tc.before) {
					t.Fatal("backup mismatch", e)
				}
			}
			if e = a.rollbackRepair(context.Background(), p.ID, approveFixture); e != nil {
				t.Fatal(e)
			}
			assertTarget(t, target, tc.before, tc.beforeMode)
			if e = a.applyRepair(context.Background(), p.ID, approveFixture); e == nil {
				t.Fatal("plan replay accepted")
			}
		})
	}
}

func TestRepairDenialAndCancellationLeaveNoBackupOrChange(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		a, scope := testRepairApp(t)
		target := filepath.Join(scope, "app.json")
		original := append([]byte{239, 187, 191}, []byte(`{"ok":true}`)...)
		os.WriteFile(target, original, 0600)
		p, _, e := a.proposeRepair(scope, "json-bom", "app.json")
		if e != nil {
			t.Fatal(e)
		}
		ctx, stop := context.WithCancel(context.Background())
		approval := func(context.Context, string, string) error {
			if cancel {
				stop()
				return nil
			}
			return errDenied
		}
		e = a.applyRepair(ctx, p.ID, approval)
		stop()
		if e == nil {
			t.Fatal("denial/cancellation ignored")
		}
		assertTarget(t, target, original, 0600)
		for _, kind := range []string{"records", "backups"} {
			entries, _ := os.ReadDir(a.repairDir(kind))
			if len(entries) != 0 {
				t.Fatalf("%s written before approval", kind)
			}
		}
	}
}

func TestRepairRejectsStaleAndReplacedTargets(t *testing.T) {
	for _, when := range []string{"before", "during", "replacement", "scope"} {
		t.Run(when, func(t *testing.T) {
			a, scope := testRepairApp(t)
			target := filepath.Join(scope, "app.txt")
			os.WriteFile(target, []byte("a\r\n"), 0600)
			p, _, e := a.proposeRepair(scope, "normalize-crlf", "app.txt")
			if e != nil {
				t.Fatal(e)
			}
			mutate := func() {
				switch when {
				case "replacement":
					os.Rename(target, target+".old")
					os.WriteFile(target, []byte("a\r\n"), 0600)
				case "scope":
					os.Rename(scope, scope+"-old")
					os.Mkdir(scope, 0700)
					os.WriteFile(target, []byte("a\r\n"), 0600)
				default:
					os.WriteFile(target, []byte("external edit\r\n"), 0600)
				}
			}
			if when != "during" {
				mutate()
			}
			called := false
			e = a.applyRepair(context.Background(), p.ID, func(context.Context, string, string) error {
				called = true
				if when == "during" {
					mutate()
				}
				return nil
			})
			if e == nil {
				t.Fatal("stale/replaced target modified")
			}
			if when != "during" && called {
				t.Fatal("asked approval for an already stale plan")
			}
		})
	}
}

func TestRollbackRefusesLaterEditsAndBackupTampering(t *testing.T) {
	for _, tamper := range []bool{false, true} {
		a, scope := testRepairApp(t)
		target := filepath.Join(scope, "app.txt")
		os.WriteFile(target, []byte("a\r\n"), 0600)
		p, _, _ := a.proposeRepair(scope, "normalize-crlf", "app.txt")
		if e := a.applyRepair(context.Background(), p.ID, approveFixture); e != nil {
			t.Fatal(e)
		}
		if tamper {
			os.WriteFile(filepath.Join(a.repairDir("backups"), p.ID+".bin"), []byte("malicious"), 0600)
		} else {
			os.WriteFile(target, []byte("later edit"), 0600)
		}
		if e := a.rollbackRepair(context.Background(), p.ID, approveFixture); e == nil {
			t.Fatal("unsafe rollback accepted")
		}
	}
}

func TestRollbackRefusesScopeMovedDuringReview(t *testing.T) {
	a, scope := testRepairApp(t)
	target := filepath.Join(scope, "app.txt")
	os.WriteFile(target, []byte("a\r\n"), 0600)
	p, _, err := a.proposeRepair(scope, "normalize-crlf", "app.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.applyRepair(context.Background(), p.ID, approveFixture); err != nil {
		t.Fatal(err)
	}
	err = a.rollbackRepair(context.Background(), p.ID, func(context.Context, string, string) error {
		if e := os.Rename(scope, scope+"-moved"); e != nil {
			t.Fatal(e)
		}
		return os.Mkdir(scope, 0700)
	})
	if err == nil {
		t.Fatal("rollback followed a moved scope")
	}
	assertTarget(t, filepath.Join(scope+"-moved", "app.txt"), []byte("a\n"), 0600)
}

func TestExecutedPlansDoNotExhaustPendingPlanBudget(t *testing.T) {
	a, scope := testRepairApp(t)
	os.WriteFile(filepath.Join(scope, "app.txt"), []byte("a\r\n"), 0600)
	for n := 0; n < 100; n++ {
		name := fmt.Sprintf("%032x.json", n)
		if err := os.WriteFile(filepath.Join(a.repairDir("plans"), name), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := a.proposeRepair(scope, "normalize-crlf", "app.txt"); err == nil {
		t.Fatal("pending plan budget not enforced")
	}
	for n := 0; n < 100; n++ {
		name := fmt.Sprintf("%032x.json", n)
		if err := os.WriteFile(filepath.Join(a.repairDir("records"), name), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := a.proposeRepair(scope, "normalize-crlf", "app.txt"); err != nil {
		t.Fatal("retained execution history blocked new plans:", err)
	}
}

func TestRepairPathsTypesAndUnknownArgumentsDenied(t *testing.T) {
	a, scope := testRepairApp(t)
	outside := filepath.Join(filepath.Dir(scope), "outside.txt")
	os.WriteFile(outside, []byte("a\r\n"), 0600)
	os.Symlink(outside, filepath.Join(scope, "symlink.txt"))
	os.Link(outside, filepath.Join(scope, "hardlink.txt"))
	syscall.Mkfifo(filepath.Join(scope, "pipe.txt"), 0600)
	os.WriteFile(filepath.Join(scope, ".env"), []byte("a\r\n"), 0600)
	os.WriteFile(filepath.Join(scope, "secret.txt"), []byte("a\r\n"), 0600)
	for _, name := range []string{"../outside.txt", outside, "symlink.txt", "hardlink.txt", "pipe.txt", ".env", "secret.txt", "sub/file.txt", "x\napply"} {
		if _, _, e := a.proposeRepair(scope, "normalize-crlf", name); e == nil {
			t.Errorf("accepted unsafe target: %q", name)
		}
	}
	if _, _, e := a.proposeRepair(scope, "shell", "outside.txt"); e == nil {
		t.Fatal("shell recipe accepted")
	}
	os.Chmod(scope, 0777)
	if _, _, e := a.proposeRepair(scope, "private-mode", ".env"); e == nil {
		t.Fatal("shared scope accepted")
	}
	var p repairPlan
	if e := strictJSON([]byte(`{"version":1,"approved":true}`), &p); e == nil {
		t.Fatal("unknown approval field accepted")
	}
}

func TestModelCannotApproveOrCallExecutor(t *testing.T) {
	a, scope := testRepairApp(t)
	target := filepath.Join(scope, "app.txt")
	os.WriteFile(target, []byte("a\r\n"), 0600)
	p, _, e := a.proposeRepair(scope, "normalize-crlf", "app.txt")
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("MAVKA_COMPONENT", "model")
	if e = a.applyRepair(context.Background(), p.ID, approveFixture); e == nil {
		t.Fatal("model called executor")
	}
	for _, request := range []string{
		`{"name":"apply_repair","arguments":{"id":"` + p.ID + `","approved":true}}`,
		`{"name":"propose_repair","arguments":{"action":"normalize-crlf","path":"app.txt","approved":true}}`,
		`{"name":"run_shell_command","arguments":{"command":"sudo chmod -R 777 /"}}`,
	} {
		input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + request + `}` + "\n"
		var out bytes.Buffer
		if e = a.runMCP(context.Background(), strings.NewReader(input), &out, scope); e != nil {
			t.Fatal(e)
		}
		var response struct {
			Result struct {
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		if e = json.Unmarshal(out.Bytes(), &response); e != nil || !response.Result.IsError {
			t.Fatal(out.String(), e)
		}
	}
	assertTarget(t, target, []byte("a\r\n"), 0600)
}

func TestExpiredRepairPlanDenied(t *testing.T) {
	a, scope := testRepairApp(t)
	os.WriteFile(filepath.Join(scope, "app.txt"), []byte("a\r\n"), 0600)
	p, _, e := a.proposeRepair(scope, "normalize-crlf", "app.txt")
	if e != nil {
		t.Fatal(e)
	}
	p.Created = time.Now().Add(-time.Hour)
	writeJSON(filepath.Join(a.repairDir("plans"), p.ID+".json"), p)
	if e = a.applyRepair(context.Background(), p.ID, approveFixture); e == nil || !strings.Contains(e.Error(), "expired") {
		t.Fatal("expired plan accepted", e)
	}
}

func TestRepairRestoresBackupAfterPartialWriteFailure(t *testing.T) {
	a, scope := testRepairApp(t)
	target := filepath.Join(scope, "app.txt")
	original := []byte("first\r\nsecond\r\n")
	if err := os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	// The lab uses umask 077; set the fixture's intended original mode explicitly.
	if err := os.Chmod(target, 0640); err != nil {
		t.Fatal(err)
	}
	assertTarget(t, target, original, 0640)
	p, _, err := a.proposeRepair(scope, "normalize-crlf", "app.txt")
	if err != nil {
		t.Fatal(err)
	}
	err = a.applyRepairUsing(context.Background(), p.ID, approveFixture, func(f *os.File, e repairEffect) error {
		if _, err := f.WriteAt([]byte("broken"), 0); err != nil {
			return err
		}
		return errors.New("simulated disk I/O failure")
	})
	if err == nil {
		t.Fatal("I/O failure ignored")
	}
	assertTarget(t, target, original, 0640)
	var r repairRecord
	if err = a.readRepairJSON("records", p.ID, &r); err != nil || r.Status != "failed-restored" {
		t.Fatalf("recovery not recorded: %+v %v", r, err)
	}
}
