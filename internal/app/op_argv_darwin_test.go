//go:build darwin

package app

import (
	"context"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"
)

func TestProcessArgvPreservesBoundaries(t *testing.T) {
	// A synthetic test process waits on stdin. No 1Password command is run.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, executable, "-test.run=TestProcessArgvChild", "--", "Item with spaces", "", "--fields=label=API Key", "password=DO_NOT_DISPLAY")
	child.Args[0] = "op"
	child.Env = []string{"MAVKA_ARGV_TEST_CHILD=1", "FIXTURE_ENV=DO_NOT_DECODE_ENV"}
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); child.Wait() }()
	got, err := readOPArgv(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, child.Args) {
		t.Fatalf("argument boundaries differ: count %d", len(got))
	}
}
func TestProcessArgvChild(t *testing.T) {
	if os.Getenv("MAVKA_ARGV_TEST_CHILD") != "1" {
		return
	}
	var b [1]byte
	_, _ = os.Stdin.Read(b[:])
	os.Exit(0)
}
