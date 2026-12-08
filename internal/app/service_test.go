package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixtureService struct {
	state                        serviceState
	starts, stops                int
	startHook                    func()
	exitImmediately, stopFailure bool
	unknownStart                 bool
}

func (f *fixtureService) observe(ctx context.Context, spec serviceSpec, path string) (serviceState, error) {
	return f.state, nil
}
func (f *fixtureService) start(ctx context.Context, label string) (int, error) {
	f.starts++
	if f.unknownStart {
		return 0, errors.New("fixture start result is unknown")
	}
	f.state.Runs++
	f.state.PID = 4242
	f.state.State = "running"
	if f.startHook != nil {
		f.startHook()
	}
	if f.exitImmediately {
		f.state.PID = 0
		f.state.State = "not running"
		f.state.Exit = 23
	}
	return 4242, nil
}
func (f *fixtureService) stop(ctx context.Context, label string) error {
	f.stops++
	if f.stopFailure {
		return errors.New("fixture refuses SIGTERM")
	}
	f.state.PID = 0
	f.state.State = "not running"
	f.state.Exit = 0
	return nil
}

var fastServicePolicy = servicePolicy{2 * time.Millisecond, time.Millisecond, 5 * time.Millisecond}

func fixturePlist(label, program, extra string) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>%s</string><key>ProgramArguments</key><array><string>%s</string></array><key>RunAtLoad</key><true/><key>KeepAlive</key><false/>%s</dict></plist>`, label, program, extra))
}
func serviceFixture(t *testing.T) (*App, string, *fixtureService, repairPlan) {
	t.Helper()
	a, scope := testRepairApp(t)
	program := filepath.Join(scope, "fixture-program")
	if err := os.WriteFile(program, []byte("test-only executable; never launched by the fake controller"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, "agent.plist"), fixturePlist("local.mavka.test", program, ""), 0600); err != nil {
		t.Fatal(err)
	}
	f := &fixtureService{state: serviceState{Configuration: strings.Repeat("a", 64), State: "not running", Runs: 1, Exit: 23, ExitKnown: true, Override: "default"}}
	p, err := a.proposeService(context.Background(), scope, "local.mavka.test", "agent.plist", f)
	if err != nil {
		t.Fatal(err)
	}
	return a, scope, f, p
}

func TestServiceApprovalBackupVerificationAndRollback(t *testing.T) {
	a, scope, f, p := serviceFixture(t)
	original, _ := os.ReadFile(filepath.Join(scope, "agent.plist"))
	f.startHook = func() {
		b, err := a.readBackup(p.ID)
		if err != nil || !bytes.Equal(b, original) {
			t.Fatal("backup missing before start", err)
		}
		var r repairRecord
		if err = a.readRepairJSON("records", p.ID, &r); err != nil || r.Status != "applying" {
			t.Fatal("journal missing before start", err)
		}
	}
	approve := func(ctx context.Context, preview, phrase string) error {
		for _, s := range []string{"SIGTERM", "outside the model sandbox", "cannot restore", "kickstart -p", p.Service.Executable, "Existing arguments"} {
			if !strings.Contains(preview, s) {
				t.Fatalf("review omits %q", s)
			}
		}
		if phrase != "apply "+p.ID+" "+planDigest(p) {
			t.Fatal("unbound approval")
		}
		return nil
	}
	if err := a.applyService(context.Background(), p.ID, approve, f, fastServicePolicy); err != nil {
		t.Fatal(err)
	}
	if f.starts != 1 || f.stops != 0 || f.state.PID != 4242 {
		t.Fatal("restart lifecycle", f)
	}
	if err := a.rollbackService(context.Background(), p.ID, approveFixture, f, fastServicePolicy); err != nil {
		t.Fatal(err)
	}
	if f.stops != 1 || f.state.PID != 0 {
		t.Fatal("not restored to stopped")
	}
	b, _ := os.ReadFile(filepath.Join(scope, "agent.plist"))
	if !bytes.Equal(b, original) {
		t.Fatal("definition mutated")
	}
	var r repairRecord
	a.readRepairJSON("records", p.ID, &r)
	if r.Status != "rolled-back" {
		t.Fatal(r.Status)
	}
	if err := a.applyService(context.Background(), p.ID, approveFixture, f, fastServicePolicy); err == nil {
		t.Fatal("replay accepted")
	}
}

func TestServiceDenialCancellationAndStaleReview(t *testing.T) {
	for _, mode := range []string{"deny", "cancel", "plist", "program", "service", "enable", "expired", "session-lock"} {
		t.Run(mode, func(t *testing.T) {
			a, scope, f, p := serviceFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "expired" {
				p.Created = time.Now().Add(-time.Hour)
				writeJSON(filepath.Join(a.repairDir("plans"), p.ID+".json"), p)
			}
			if mode == "session-lock" {
				l, err := acquire(filepath.Join(a.State, "session.lock"))
				if err != nil {
					t.Fatal(err)
				}
				defer release(l)
			}
			err := a.applyService(ctx, p.ID, func(context.Context, string, string) error {
				switch mode {
				case "deny":
					return errDenied
				case "cancel":
					cancel()
				case "plist":
					os.WriteFile(filepath.Join(scope, "agent.plist"), []byte("changed"), 0600)
				case "program":
					os.WriteFile(p.Service.Executable, []byte("changed"), 0700)
				case "service":
					f.state.PID = 999
					f.state.State = "running"
				case "enable":
					f.state.Configuration = strings.Repeat("b", 64)
				}
				return nil
			}, f, fastServicePolicy)
			if err == nil || f.starts != 0 || f.stops != 0 {
				t.Fatal("unsafe start", mode, err)
			}
			entries, _ := os.ReadDir(a.repairDir("backups"))
			if len(entries) != 0 {
				t.Fatal("backup written before accepted approval")
			}
		})
	}
}

func TestServiceFailureAndCancellationRecovery(t *testing.T) {
	for _, mode := range []string{"exit", "cancel", "cannot-stop", "unknown-start"} {
		t.Run(mode, func(t *testing.T) {
			a, _, f, p := serviceFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "exit" {
				f.exitImmediately = true
			} else {
				f.startHook = cancel
			}
			f.stopFailure = mode == "cannot-stop"
			f.unknownStart = mode == "unknown-start"
			err := a.applyService(ctx, p.ID, approveFixture, f, fastServicePolicy)
			if err == nil {
				t.Fatal("failed restart reported success")
			}
			var r repairRecord
			a.readRepairJSON("records", p.ID, &r)
			want := "failed-restored"
			if mode == "cannot-stop" || mode == "unknown-start" {
				want = "recovery-required"
			}
			if r.Status != want {
				t.Fatal(r.Status, err)
			}
			if mode != "cannot-stop" && f.state.PID != 0 {
				t.Fatal("service left running")
			}
			if mode == "unknown-start" && f.stops != 0 {
				t.Fatal("unknown service instance was stopped")
			}
		})
	}
}

func TestServiceRollbackRefusesReplacementEditsAndTamperedBackup(t *testing.T) {
	for _, mode := range []string{"replacement", "plist", "backup", "during-review", "deny"} {
		t.Run(mode, func(t *testing.T) {
			a, scope, f, p := serviceFixture(t)
			if err := a.applyService(context.Background(), p.ID, approveFixture, f, fastServicePolicy); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "replacement":
				f.state.PID++
				f.state.Runs++
			case "plist":
				os.WriteFile(filepath.Join(scope, "agent.plist"), []byte("changed"), 0600)
			case "backup":
				os.WriteFile(filepath.Join(a.repairDir("backups"), p.ID+".bin"), []byte("changed"), 0600)
			}
			err := a.rollbackService(context.Background(), p.ID, func(context.Context, string, string) error {
				if mode == "deny" {
					return errDenied
				}
				if mode == "during-review" {
					f.state.PID++
					f.state.Runs++
				}
				return nil
			}, f, fastServicePolicy)
			if err == nil || f.stops != 0 {
				t.Fatal("unsafe rollback", err)
			}
		})
	}
}

func TestServicePlanningScopeAndEligibility(t *testing.T) {
	for _, mode := range []string{"running", "idle", "disabled", "apple", "domain", "missing-label", "wrong-label", "symlink", "shared-plist"} {
		t.Run(mode, func(t *testing.T) {
			a, scope, f, _ := serviceFixture(t)
			label := "local.mavka.test"
			switch mode {
			case "running":
				f.state.PID = 88
				f.state.State = "running"
			case "idle":
				f.state.Exit = 0
			case "disabled":
				f.state.Override = "disabled"
			case "apple":
				label = "com.apple.agent"
			case "domain":
				label = "system/agent"
			case "missing-label":
				label = ""
			case "wrong-label":
				label = "different.agent"
			case "symlink":
				os.Rename(filepath.Join(scope, "agent.plist"), filepath.Join(scope, "real.plist"))
				os.Symlink("real.plist", filepath.Join(scope, "agent.plist"))
			case "shared-plist":
				os.Chmod(filepath.Join(scope, "agent.plist"), 0666)
			}
			if _, err := a.proposeService(context.Background(), scope, label, "agent.plist", f); err == nil {
				t.Fatal("unsafe plan", mode)
			}
		})
	}
}

func TestServiceMCPDoesNotSupplySelectionOrApproval(t *testing.T) {
	a, scope, _, p := serviceFixture(t)
	for _, args := range []string{`{"action":"service-restart","path":"agent.plist"}`, `{"action":"service-restart","path":"agent.plist","service":"local.mavka.test","approved":true}`} {
		var out bytes.Buffer
		input := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"propose_repair","arguments":%s}}`+"\n", args)
		if err := a.runMCP(context.Background(), strings.NewReader(input), &out, scope); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), `"isError":true`) {
			t.Fatal("model self-selected/approved a service", out.String())
		}
	}
	t.Setenv("MAVKA_COMPONENT", "model")
	f := &fixtureService{}
	if err := a.applyService(context.Background(), p.ID, approveFixture, f, fastServicePolicy); err == nil || f.starts != 0 {
		t.Fatal("model executed service")
	}
}

func TestServicePlistRejectsActivationAndDuplicateKeys(t *testing.T) {
	for _, extra := range []string{`<key>KeepAlive</key><true/>`, `<key>Sockets</key><dict/>`, `<key>StartInterval</key><integer>10</integer>`, `<key>MachServices</key><dict/>`, `<key>WatchPaths</key><array/>`, `<key>EnvironmentVariables</key><dict/>`, `<key>AbandonProcessGroup</key><true/>`, `<key>Label</key><string>other</string>`} {
		if _, err := parseServicePlist(fixturePlist("local.mavka.test", "/usr/bin/true", extra), "local.mavka.test"); err == nil {
			t.Fatal("unsupported setting accepted", extra)
		}
	}
	if _, err := parseServicePlist(append(fixturePlist("local.mavka.test", "/usr/bin/true", ""), []byte("<extra/>")...), "local.mavka.test"); err == nil {
		t.Fatal("trailing XML accepted")
	}
}

func TestServicePrintParserFailsClosedAndTracksLoadedIdentity(t *testing.T) {
	spec := serviceSpec{Label: "local.mavka.test", Program: "/usr/bin/true", Arguments: []string{"/usr/bin/true"}, RunAtLoad: true}
	raw := serviceTarget(spec.Label) + ` = {
	path = /fixture/agent.plist
	type = LaunchAgent
	state = not running
	program = /usr/bin/true
	arguments = {
		/usr/bin/true
	}
	runs = 1
	last exit code = 23
	resource coalition = {
		ID = 1
		type = resource
		state = active
		active count = 1
		name = local.mavka.test
	}
	jetsam coalition = {
		ID = 2
		type = jetsam
		name = local.mavka.test
	}
	properties = runatload | inferred program
}`
	before, err := parseServicePrint(raw, serviceTarget(spec.Label), spec, "/fixture/agent.plist", "default")
	if err != nil || !failedService(before) {
		t.Fatal(before, err)
	}
	running := strings.Replace(raw, "state = not running", "state = running\n\tpid = 4242", 1)
	running = strings.Replace(running, "runs = 1", "runs = 2", 1)
	after, err := parseServicePrint(running, serviceTarget(spec.Label), spec, "/fixture/agent.plist", "default")
	if err != nil || after.Configuration != before.Configuration {
		t.Fatal(after, err)
	}
	replaced := strings.Replace(running, "ID = 1", "ID = 3", 1)
	other, err := parseServicePrint(replaced, serviceTarget(spec.Label), spec, "/fixture/agent.plist", "default")
	if err != nil || other.Configuration == before.Configuration {
		t.Fatal("replacement identity not detected", err)
	}
	for _, bad := range []string{strings.Replace(raw, "inferred program", "keepalive", 1), strings.Replace(raw, "type = LaunchAgent", "type = LaunchDaemon", 1), strings.Replace(raw, "runs = 1", "runs = 1\n\tnew setting = 9", 1), strings.Replace(raw, "program = /usr/bin/true", "program = /bin/sh", 1), raw + "garbage"} {
		if _, err := parseServicePrint(bad, serviceTarget(spec.Label), spec, "/fixture/agent.plist", "default"); err == nil {
			t.Fatal("unsafe/unknown loaded definition accepted")
		}
	}
	if v, err := parseServiceOverride("disabled services = {\n\t\"local.mavka.test\" => disabled\n}", spec.Label); err != nil || v != "disabled" {
		t.Fatal(v, err)
	}
}
