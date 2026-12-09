package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type opPreview struct {
	PID     int    `json:"pid"`
	Summary string `json:"summary"`
	Detail  string `json:"detail"`
}
type opSnapshot struct {
	Processes []opPreview `json:"processes"`
	Limited   bool        `json:"limited"`
}

// A bounded writer prevents an unexpectedly long process listing from being
// retained. Discard stderr; it can contain arguments. No environment is read.
type previewBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *previewBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if n > b.limit-b.Len() {
		b.exceeded = true
		p = p[:max(0, b.limit-b.Len())]
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}
func previewCommand(ctx context.Context, limit int, command string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, command, args...)
	c.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	c.WaitDelay = 100 * time.Millisecond
	b := &previewBuffer{limit: limit}
	c.Stdout = b
	c.Stderr = io.Discard
	err := c.Run()
	if b.exceeded {
		return "", errors.New("process output exceeded limit")
	}
	return b.String(), err
}

// Process arguments are not a trustworthy argv encoding on ps. Emit only a
// recognized action and a few fixed formatting flags; never copy free arguments,
// references, field values, tokens, or an op run child command into output.
func summarizeOP(args string) (string, string) {
	fields := strings.Fields(args)
	if len(fields) == 0 || filepath.Base(fields[0]) != "op" {
		return "op (arguments hidden)", "Command unavailable; no authorization outcome is known."
	}
	fields = fields[1:]
	if len(fields) == 1 && fields[0] == "daemon" {
		return "", ""
	}
	summary := "op (arguments hidden)"
	detail := "Arguments may contain secrets and are hidden. No authorization outcome is known."
	if len(fields) >= 2 {
		action := fields[0] + " " + fields[1]
		switch action {
		case "item list", "vault list", "account list":
			summary = "op " + action
			detail = "Lists metadata. Returned items are not observed."
		case "item get":
			summary = "op item get"
			detail = "Requests an item; target and field selectors are hidden. Returned values are not observed."
		case "item create", "item edit", "item delete", "item archive", "document get", "document create", "document edit":
			summary = "op " + action
		}
		if summary != "op (arguments hidden)" {
			rest := fields[2:]
			hidden := false
			formatSeen := false
			for _, f := range rest {
				if !formatSeen && (f == "--format=json" || f == "--format=csv" || f == "--format=table") {
					formatSeen = true
					summary += " " + f
				} else {
					hidden = true
				}
			}
			if hidden {
				summary += " [arguments hidden]"
			}
		}
	}
	if summary == "op (arguments hidden)" && len(fields) > 0 {
		switch fields[0] {
		case "read":
			summary = "op read [reference hidden]"
			detail = "Requests a secret reference. Its value is never observed."
		case "run", "inject", "signin", "signout", "export":
			summary = "op " + fields[0] + " [arguments hidden]"
		}
	}
	return summary, detail
}
func collectOPPreview(ctx context.Context) (opSnapshot, error) {
	result := opSnapshot{Processes: []opPreview{}}
	if runtime.GOOS != "darwin" {
		return result, errors.New("CLI process preview is available on macOS")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	uid := strconv.Itoa(os.Getuid())
	pids, err := previewCommand(ctx, 4096, "/usr/bin/pgrep", "-x", "-u", uid, "op")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return result, nil
		}
		return result, errors.New("cannot inspect your running op processes")
	}
	ids := strings.Fields(pids)
	if len(ids) > 8 {
		result.Limited = true
		ids = ids[:8]
	}
	for _, id := range ids {
		pid, e := strconv.Atoi(id)
		if e != nil || pid <= 0 {
			continue
		}
		// Check owner, executable name, and start time before and after args to
		// reject disappearance or PID reuse. These are observations, not identities
		// authenticated by 1Password; a process named op can be impersonated.
		identity, e := previewCommand(ctx, 2048, "/bin/ps", "-ww", "-p", id, "-o", "uid=,lstart=,comm=")
		f := strings.Fields(identity)
		if e != nil || len(f) < 7 || f[0] != uid || filepath.Base(f[len(f)-1]) != "op" {
			continue
		}
		args, e := previewCommand(ctx, 8192, "/bin/ps", "-ww", "-p", id, "-o", "args=")
		if e != nil {
			result.Limited = true
			continue
		}
		after, e := previewCommand(ctx, 2048, "/bin/ps", "-ww", "-p", id, "-o", "uid=,lstart=,comm=")
		if e != nil || identity != after {
			continue
		}
		summary, detail := summarizeOP(args)
		if summary == "" {
			continue
		}
		result.Processes = append(result.Processes, opPreview{PID: pid, Summary: summary, Detail: detail})
	}
	if ctx.Err() != nil {
		result.Limited = true
	}
	return result, nil
}
func opPreviewCLI(ctx context.Context, output io.Writer) error {
	result, err := collectOPPreview(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}
