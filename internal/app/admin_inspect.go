package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var serviceLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func processEvidence(ctx context.Context, pid string) (string, error) {
	// macOS ps/top are setuid programs and cannot execute in the sandbox.
	// lsof provides process identities without elevation or command-line values.
	args := []string{"-nP", "-a", "-d", "txt", "-F", "pcu"}
	if pid != "" {
		args = append(args, "-p", pid)
	}
	s, err := command(ctx, "/usr/sbin/lsof", args...)
	return "UNTRUSTED PROCESS IDENTITIES (visible processes only; CPU/RAM measurements are unavailable).\nFields: p=PID, c=command, u=UID; f identifies executable mappings.\n" + s, err
}

func (i *Inspector) adminInspect(ctx context.Context, kind, path string) (string, error) {
	if kind == "stat" || kind == "json-check" || kind == "plist-check" || kind == "text-check" {
		f, err := i.openRelative(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return "", err
		}
		if kind == "stat" {
			s, err := stateOf(info)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("UNTRUSTED FILE METADATA: %q\nType/mode: %s\nOwner UID: %d; GID: %d\nSize: %d bytes\nModified: %s\nPOSIX permissions do not show ACL grants.\n", path, info.Mode(), s.UID, s.GID, s.Size, info.ModTime().Format(time.RFC3339)), nil
		}
		if !info.Mode().IsRegular() || info.Size() > repairLimit {
			return "", errors.New("validation requires a regular file <=1 MiB")
		}
		b, err := io.ReadAll(io.LimitReader(f, repairLimit+1))
		if err != nil {
			return "", err
		}
		if len(b) > repairLimit {
			return "", errors.New("validation size limit exceeded")
		}
		if kind == "text-check" {
			return fmt.Sprintf("Text format: %q\nUTF-8: %t\nLeading UTF-8 BOM: %t\nCRLF line endings: %d\nNUL bytes: %d\nSize: %d bytes\n", path, utf8.Valid(b), bytes.HasPrefix(b, []byte{239, 187, 191}), bytes.Count(b, []byte("\r\n")), bytes.Count(b, []byte{0}), len(b)), nil
		}
		if kind == "json-check" {
			if bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}) {
				return "Invalid JSON: UTF-8 BOM at byte 0. The json-bom repair recipe may be proposed if the remaining JSON is valid.", nil
			}
			var v any
			dec := json.NewDecoder(bytes.NewReader(b))
			dec.UseNumber()
			err = dec.Decode(&v)
			if err == nil {
				var extra any
				err = dec.Decode(&extra)
				if err == io.EOF {
					return "Valid single JSON document; values were not disclosed.", nil
				}
				if err == nil {
					err = errors.New("multiple JSON values")
				}
			}
			return "Invalid JSON: " + redact(err.Error()), nil
		}
		if runtime.GOOS != "darwin" {
			return "", errors.New("plist validation is macOS-only")
		}
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		wrapped, err := diagnosticCommand("/usr/bin/plutil", "-lint", "-")
		if err != nil {
			return "", err
		}
		cmd := exec.CommandContext(ctx, wrapped.Path, wrapped.Args[1:]...)
		cmd.Stdin = bytes.NewReader(b)
		cmd.Env = wrapped.Env
		cmd.WaitDelay = time.Second
		var out boundedBuffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		err = cmd.Run()
		return redact(out.String()), err
	}
	if runtime.GOOS != "darwin" {
		return "", errors.New("live administrative diagnostics are macOS-only")
	}
	switch kind {
	case "service":
		if !serviceLabel.MatchString(path) {
			return "", errors.New("provide one user service label, without a domain or command")
		}
		return command(ctx, "/bin/launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), path))
	case "process", "ports":
		n, err := strconv.Atoi(path)
		max := 99999999
		if kind == "ports" {
			max = 65535
		}
		if err != nil || n < 1 || n > max || strconv.Itoa(n) != path {
			return "", errors.New("provide one valid positive PID or TCP port number")
		}
		if kind == "process" {
			return processEvidence(ctx, path)
		}
		return command(ctx, "/usr/sbin/lsof", "-nP", "-iTCP:"+path, "-sTCP:LISTEN")
	case "dns":
		return command(ctx, "/usr/sbin/scutil", "--dns")
	case "routes":
		return command(ctx, "/usr/sbin/netstat", "-rn", "-f", "inet")
	case "proxies":
		return command(ctx, "/usr/sbin/scutil", "--proxy")
	case "pressure":
		return command(ctx, "/usr/bin/memory_pressure", "-Q")
	case "security":
		var out strings.Builder
		for _, args := range [][]string{{"/usr/bin/csrutil", "status"}, {"/usr/sbin/spctl", "--status"}, {"/usr/bin/fdesetup", "status"}} {
			s, err := command(ctx, args[0], args[1:]...)
			fmt.Fprintf(&out, "$ %s\n%s\n", strings.Join(args, " "), s)
			if err != nil {
				fmt.Fprintf(&out, "Observation unavailable without additional privileges: %v\n", err)
			}
		}
		s := out.String()
		if len(s) > outputLimit {
			s = s[:outputLimit]
		}
		return s, nil
	default:
		return "", fmt.Errorf("unsupported diagnostic %q; unrestricted commands are unavailable", kind)
	}
}
