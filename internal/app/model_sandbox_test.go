package app

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestModelSandboxPreventsHostWritesAndBackupReads(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS sandbox")
	}
	a, scope := testRepairApp(t)
	session := filepath.Join(a.State, "session-test")
	os.Mkdir(session, 0700)
	target := filepath.Join(scope, "target.txt")
	os.WriteFile(target, []byte("unchanged"), 0600)
	os.Chmod(target, 0644)
	os.WriteFile(filepath.Join(scope, "valid.plist"), []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>fixture</string></dict></plist>`), 0600)
	os.WriteFile(filepath.Join(a.repairDir("plans"), "recorded.json"), []byte("{}"), 0600)
	os.WriteFile(filepath.Join(a.repairDir("records"), "recorded.json"), []byte("{}"), 0600)
	backup := filepath.Join(a.repairDir("backups"), "private.bin")
	os.WriteFile(backup, []byte("private-backup"), 0600)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	a.Config.Port = ln.Addr().(*net.TCPAddr).Port
	other, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	go func() {
		c, e := ln.Accept()
		if e == nil {
			c.Close()
		}
	}()
	exe, _ := os.Executable()
	cmd, e := a.modelSandboxCommand(session, exe, "-test.run=^TestModelSandboxChild$")
	if e != nil {
		t.Fatal(e)
	}
	cmd.Env = append(cmd.Env, "MAVKA_SANDBOX_TEST=1", "MAVKA_TEST_TARGET="+target, "MAVKA_TEST_BACKUP="+backup, "MAVKA_TEST_RECORD="+filepath.Join(a.repairDir("records"), "forged.json"), "MAVKA_TEST_SESSION="+session, "MAVKA_TEST_PLAN="+filepath.Join(a.repairDir("plans"), "new.json"), "MAVKA_TEST_ADDRESS="+ln.Addr().String(), "MAVKA_TEST_OTHER="+other.Addr().String())
	cmd.Env = append(cmd.Env, "MAVKA_TEST_STATE="+a.State, "MAVKA_COMPONENT=model")
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("model sandbox: %s %v", b, e)
	}
	b, _ := os.ReadFile(target)
	if string(b) != "unchanged" {
		t.Fatal("target changed")
	}
}

func TestModelSandboxChild(t *testing.T) {
	if os.Getenv("MAVKA_SANDBOX_TEST") != "1" {
		t.Skip("helper")
	}
	exe, _ := os.Executable()
	cmd := exec.Command(exe, "-test.run=^TestModelSandboxProbe$")
	cmd.Env = os.Environ()
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("descendant sandbox: %s %v", b, e)
	}
}

func TestModelSandboxProbe(t *testing.T) {
	if os.Getenv("MAVKA_SANDBOX_TEST") != "1" {
		t.Skip("helper")
	}
	for _, p := range []string{os.Getenv("MAVKA_TEST_TARGET"), os.Getenv("MAVKA_TEST_RECORD")} {
		if e := os.WriteFile(p, []byte("forged"), 0600); !os.IsPermission(e) {
			t.Fatalf("host write should be denied: %s %v", p, e)
		}
	}
	if _, e := os.ReadFile(os.Getenv("MAVKA_TEST_BACKUP")); !os.IsPermission(e) {
		t.Fatalf("backup read should be denied: %v", e)
	}
	for _, p := range []string{filepath.Join(os.Getenv("MAVKA_TEST_SESSION"), "ui-state"), os.Getenv("MAVKA_TEST_PLAN")} {
		if e := os.WriteFile(p, []byte("local"), 0600); e != nil {
			t.Fatalf("private write should work: %v", e)
		}
	}
	c, e := net.DialTimeout("tcp", os.Getenv("MAVKA_TEST_ADDRESS"), time.Second)
	if e != nil {
		t.Fatalf("model endpoint blocked: %v", e)
	}
	c.Close()
	c, e = net.DialTimeout("tcp", os.Getenv("MAVKA_TEST_OTHER"), time.Second)
	if c != nil {
		c.Close()
	}
	if !errors.Is(e, syscall.EPERM) {
		t.Fatalf("other local services must be denied: %v", e)
	}
	// Fixed diagnostics inherit the stricter model sandbox, rather than trying
	// to apply a second sandbox (which macOS refuses).
	if s, err := command(context.Background(), "/bin/df", "-h", "/"); err != nil || !strings.Contains(s, "Filesystem") {
		t.Fatalf("inherited diagnostic sandbox failed: %s %v", s, err)
	}
	scope := filepath.Dir(os.Getenv("MAVKA_TEST_TARGET"))
	i, err := newInspector(scope)
	if err != nil {
		t.Fatal(err)
	}
	defer i.close()
	if s, err := i.adminInspect(context.Background(), "plist-check", "valid.plist"); err != nil || !strings.Contains(s, "OK") {
		t.Fatalf("sandboxed plist validation failed: %s %v", s, err)
	}
	if s, err := processEvidence(context.Background(), strconv.Itoa(os.Getpid())); err != nil || !strings.Contains(s, "p"+strconv.Itoa(os.Getpid())) {
		t.Fatalf("sandboxed process inspection failed: %s %v", s, err)
	}
	if s, err := i.run(context.Background(), "services", ""); err != nil || !strings.Contains(s, "service count") {
		t.Fatalf("sandboxed GUI service inspection failed: %s %v", s, err)
	}
	a := &App{State: os.Getenv("MAVKA_TEST_STATE")}
	if _, _, err := a.proposeRepair(scope, "private-mode", "target.txt"); err != nil {
		t.Fatalf("proposal with retained execution history failed: %v", err)
	}
}
