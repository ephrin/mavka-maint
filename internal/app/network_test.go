package app

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestNetworkSandboxIncludesChildren(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS sandbox")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, e := ln.Accept()
		if e == nil {
			c.Close()
		}
	}()
	exe, _ := os.Executable()
	cmd, err := sandboxCommand(exe, "-test.run=^TestSandboxChild$")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(cmd.Env, "MAVKA_TEST_ADDRESS="+ln.Addr().String())
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sandbox child failed: %s %v", b, err)
	}
}

func TestSandboxChild(t *testing.T) {
	address := os.Getenv("MAVKA_TEST_ADDRESS")
	if address == "" {
		t.Skip("helper")
	}
	// A second exec verifies that a child tool inherits the network boundary.
	exe, _ := os.Executable()
	cmd := exec.Command(exe, "-test.run=^TestSandboxNetworkProbe$")
	cmd.Env = os.Environ()
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("inherited boundary failed: %s %v", b, err)
	}
}

func TestSandboxNetworkProbe(t *testing.T) {
	address := os.Getenv("MAVKA_TEST_ADDRESS")
	if address == "" {
		t.Skip("helper")
	}
	c, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatalf("loopback blocked: %v", err)
	}
	c.Close()
	c, err = net.DialTimeout("tcp", "192.0.2.1:443", 500*time.Millisecond)
	if c != nil {
		c.Close()
	}
	if !errors.Is(err, syscall.EPERM) {
		t.Fatalf("expected OS permission denial for external egress, got %v", err)
	}
}
