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
	PID     int       `json:"pid"`
	Summary string    `json:"summary"`
	Detail  string    `json:"detail"`
	Target  *opTarget `json:"target,omitempty"`
}
type opSnapshot struct {
	Processes []opPreview `json:"processes"`
	Limited   bool        `json:"limited"`
}

// A bounded writer prevents an unexpectedly long process listing from being
// retained. Discard stderr; never forward process-inspection error text.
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
		args, e := readOPArgv(pid)
		if e != nil {
			result.Limited = true
			result.Processes = append(result.Processes, opPreview{PID: pid, Summary: "op (selectors unavailable)", Detail: "macOS could not provide a complete argument list. No command text is guessed."})
			continue
		}
		after, e := previewCommand(ctx, 2048, "/bin/ps", "-ww", "-p", id, "-o", "uid=,lstart=,comm=")
		if e != nil || identity != after {
			continue
		}
		preview := summarizeOP(args)
		if preview.Summary == "" {
			continue
		}
		preview.PID = pid
		result.Processes = append(result.Processes, preview)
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
