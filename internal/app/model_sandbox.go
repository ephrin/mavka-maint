package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

// Seatbelt filters match canonical vnode paths. /var and /tmp are symlinks on
// macOS; leaving them unresolved silently weakens deny filters.
func canonicalProfilePath(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	var tail []string
	for {
		resolved, e := filepath.EvalSymlinks(p)
		if e == nil {
			for n := len(tail) - 1; n >= 0; n-- {
				resolved = filepath.Join(resolved, tail[n])
			}
			return resolved, nil
		}
		if !os.IsNotExist(e) {
			return "", e
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", errors.New("cannot resolve sandbox path")
		}
		tail = append(tail, filepath.Base(p))
		p = parent
	}
}

func (a *App) modelSandboxCommand(session, program string, args ...string) (*exec.Cmd, error) {
	// The model and MCP descendants can write only temporary UI state and plans.
	// The human executor runs separately after chat; its records and host targets
	// are outside the model process's writable set.
	if _, err := sandboxCommand(program, args...); err != nil {
		return nil, err
	}
	var pathErr error
	q := func(p string) string {
		resolved, err := canonicalProfilePath(p)
		if err != nil {
			pathErr = err
		}
		return strconv.Quote(resolved)
	}
	profile := `(version 1) (allow default) (deny network*) ` +
		fmt.Sprintf(`(allow network-outbound (remote ip "localhost:%d")) `, a.Config.Port) +
		`(deny file-write*) ` +
		`(allow file-write* (subpath ` + q(session) + `) (subpath ` + q(a.repairDir("plans")) + `)) ` +
		`(allow file-write-data (literal "/dev/null") (literal "/dev/tty") (regex #"^/dev/ttys[0-9]+$")) `
	for _, p := range []string{filepath.Join(a.Home, ".ssh"), filepath.Join(a.Home, ".gnupg"), filepath.Join(a.Home, ".aws"), filepath.Join(a.Home, ".azure"), filepath.Join(a.Home, ".kube"), filepath.Join(a.Home, ".config/gcloud"), filepath.Join(a.Home, ".config/gh"), filepath.Join(a.Home, "Library/Keychains"), a.repairDir("backups"), a.repairDir("records")} {
		profile += `(deny file-read-data (subpath ` + q(p) + `)) `
	}
	for _, p := range []string{filepath.Join(a.Home, ".netrc"), filepath.Join(a.Home, ".npmrc"), filepath.Join(a.State, "api-key")} {
		profile += `(deny file-read-data (literal ` + q(p) + `)) `
	}
	if pathErr != nil {
		return nil, pathErr
	}
	cmd := exec.Command("/usr/bin/sandbox-exec", append([]string{"-p", profile, program}, args...)...)
	cmd.Env = cleanEnv()
	return cmd, nil
}

func (a *App) modelEnv(session string) []string {
	env := []string{"MAVKA_COMPONENT=model", "TMPDIR=" + session}
	if v := os.Getenv("MAVKA_HOME"); v != "" {
		env = append(env, "MAVKA_HOME="+v)
	}
	return env
}
