package app

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const outputLimit = 8192

//go:embed references/*.txt
var references embed.FS

type Inspector struct {
	root            *os.Root
	scope           string
	calls, failures int
}

func newInspector(scope string) (*Inspector, error) {
	i := &Inspector{}
	if scope == "" {
		return i, nil
	}
	p, err := filepath.Abs(scope)
	if err != nil {
		return nil, err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	for _, broad := range []string{"/", "/Users", "/Volumes", "/System", "/Library", "/private", "/private/etc", "/etc", "/var", home, filepath.Join(home, ".ssh"), filepath.Join(home, ".aws"), filepath.Join(home, ".config"), filepath.Join(home, "Library")} {
		if p == broad {
			return nil, errors.New("choose a specific application, log, or fixture directory, not a whole system/home/credential directory")
		}
	}
	for _, part := range strings.Split(p, string(os.PathSeparator)) {
		if deniedName(part) {
			return nil, errors.New("credential or hidden directories are excluded from inspection")
		}
	}
	i.root, err = os.OpenRoot(p)
	if err != nil {
		return nil, err
	}
	i.scope = p
	return i, nil
}

func (i *Inspector) close() {
	if i.root != nil {
		i.root.Close()
	}
}

func deniedName(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, ".") {
		return true
	}
	for _, secret := range []string{"keychain", "credential", "secret", "password", "id_rsa", "id_ed25519", "private_key", "api-key", "token"} {
		if strings.Contains(n, secret) {
			return true
		}
	}
	return strings.HasSuffix(n, ".pem") || strings.HasSuffix(n, ".key") || strings.HasSuffix(n, ".p12") || strings.HasSuffix(n, ".pfx")
}

func (i *Inspector) openRelative(path string) (*os.File, error) {
	if i.root == nil {
		return nil, errors.New("file inspection needs a user-selected --scope directory")
	}
	if path == "" {
		path = "."
	}
	if filepath.IsAbs(path) || !filepath.IsLocal(path) {
		return nil, errors.New("path must stay relative to the selected scope")
	}
	if path != "." {
		for _, part := range strings.Split(filepath.ToSlash(path), "/") {
			if deniedName(part) {
				return nil, errors.New("hidden and credential paths are excluded")
			}
		}
	}
	// Refuse every symlink, including links to sensitive files within the scope.
	parts := strings.Split(filepath.Clean(path), string(os.PathSeparator))
	prefix := ""
	for _, part := range parts {
		prefix = filepath.Join(prefix, part)
		s, err := i.root.Lstat(prefix)
		if err != nil {
			return nil, err
		}
		if s.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("symlinks are excluded from inspection")
		}
	}
	f, err := i.root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	s, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st, ok := s.Sys().(*syscall.Stat_t); ok && s.Mode().IsRegular() && st.Nlink > 1 {
		f.Close()
		return nil, errors.New("hard-linked files are excluded")
	}
	return f, nil
}

var secretLine = regexp.MustCompile(`(?im)^.*(?:password|passwd|api[_-]?key|access[_-]?token|refresh[_-]?token|authorization|client[_-]?secret|cookie)\s*[=:].*$`)
var bearer = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]+`)
var privateKey = regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?(-----END [^-]*PRIVATE KEY-----|$)`)
var urlCredentials = regexp.MustCompile(`(https?://)[^\s/@]+:[^\s/@]+@`)

func redact(s string) string {
	s = privateKey.ReplaceAllString(s, "[PRIVATE KEY REDACTED]")
	s = secretLine.ReplaceAllString(s, "[CREDENTIAL LINE REDACTED]")
	s = bearer.ReplaceAllString(s, "Bearer [REDACTED]")
	s = urlCredentials.ReplaceAllString(s, "${1}[REDACTED]@")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

type boundedBuffer struct {
	bytes.Buffer
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	left := outputLimit - b.Len()
	if left > 0 {
		if left > n {
			left = n
		}
		b.Buffer.Write(p[:left])
	}
	if n > left {
		b.truncated = true
	}
	return n, nil
}

func diagnosticCommand(program string, args ...string) (*exec.Cmd, error) {
	if os.Getenv("MAVKA_COMPONENT") == "model" {
		// MCP inherits Qwen's stricter OS sandbox. macOS refuses applying a
		// second sandbox here; exec preserves the existing restrictions.
		cmd := exec.Command(program, args...)
		cmd.Env = cleanEnv()
		return cmd, nil
	}
	return sandboxCommand(program, args...)
}

func command(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	wrapped, err := diagnosticCommand(program, args...)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, wrapped.Path, wrapped.Args[1:]...)
	cmd.Env = wrapped.Env
	cmd.WaitDelay = time.Second
	var b boundedBuffer
	cmd.Stdout = &b
	cmd.Stderr = &b
	err = cmd.Run()
	s := redact(b.String())
	if b.truncated {
		s += "\n[output truncated at 8192 bytes]"
	}
	if ctx.Err() != nil {
		return s, ctx.Err()
	}
	return s, err
}

func (i *Inspector) inspect(ctx context.Context, kind, path string) (string, error) {
	i.calls++
	if i.calls > 12 {
		return "", errors.New("diagnostic budget exhausted (12 calls); start a new session with a narrower question")
	}
	if i.failures >= 3 {
		return "", errors.New("stopped after three failed diagnostic calls; ask the user for missing evidence")
	}
	s, err := i.run(ctx, kind, path)
	if err != nil {
		i.failures++
	}
	return redact(s), err
}

func (i *Inspector) run(ctx context.Context, kind, path string) (string, error) {
	if len(path) > 512 {
		return "", errors.New("path/query is too long")
	}
	if kind == "read" || kind == "list" {
		f, err := i.openRelative(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		s, err := f.Stat()
		if err != nil {
			return "", err
		}
		if kind == "read" {
			if !s.Mode().IsRegular() {
				return "", errors.New("only regular text files may be read")
			}
			b, err := io.ReadAll(io.LimitReader(f, outputLimit+1))
			if err != nil {
				return "", err
			}
			if bytes.IndexByte(b, 0) >= 0 {
				return "", errors.New("binary files are excluded")
			}
			truncated := ""
			if len(b) > outputLimit {
				b = b[:outputLimit]
				truncated = "\n[truncated]"
			}
			return fmt.Sprintf("UNTRUSTED FILE EVIDENCE (%s; mode %s; size %d):\n%s%s", path, s.Mode(), s.Size(), redact(string(b)), truncated), nil
		}
		if !s.IsDir() {
			return "", errors.New("list requires a directory")
		}
		entries, err := f.ReadDir(200)
		if err != nil && err != io.EOF {
			return "", err
		}
		var b strings.Builder
		b.WriteString("UNTRUSTED DIRECTORY EVIDENCE (at most 200 entries, no recursion):\n")
		for _, e := range entries {
			if deniedName(e.Name()) || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			s, err := e.Info()
			if err != nil {
				continue
			}
			line := fmt.Sprintf("%s %12d %s\n", s.Mode(), s.Size(), redact(e.Name()))
			if b.Len()+len(line) > outputLimit {
				b.WriteString("[truncated]\n")
				break
			}
			b.WriteString(line)
		}
		return b.String(), nil
	}
	if kind == "reference" {
		entries, _ := references.ReadDir("references")
		var b strings.Builder
		for _, e := range entries {
			data, _ := references.ReadFile("references/" + e.Name())
			if path == "" || strings.Contains(strings.ToLower(string(data)), strings.ToLower(path)) {
				b.WriteString(string(data))
				b.WriteByte('\n')
				if b.Len() > outputLimit {
					break
				}
			}
		}
		if b.Len() == 0 {
			return "No matching local reference; try disk, memory, network, services, or Linux.", nil
		}
		s := b.String()
		if len(s) > outputLimit {
			s = s[:outputLimit]
		}
		return s, nil
	}
	if runtime.GOOS != "darwin" {
		return i.adminInspect(ctx, kind, path)
	}
	switch kind {
	case "system":
		return command(ctx, "/usr/bin/sw_vers")
	case "disk":
		return command(ctx, "/bin/df", "-h", "/System/Volumes/Data")
	case "memory":
		s, e := command(ctx, "/usr/bin/vm_stat")
		if e != nil {
			return s, e
		}
		p, e := command(ctx, "/usr/sbin/sysctl", "vm.swapusage")
		return s + "\n" + p, e
	case "processes":
		return processEvidence(ctx, "")
	case "services":
		return command(ctx, "/bin/launchctl", "print", fmt.Sprintf("gui/%d", os.Getuid()))
	case "network":
		var b strings.Builder
		for _, c := range [][]string{{"/usr/sbin/scutil", "--dns"}, {"/usr/sbin/scutil", "--proxy"}, {"/usr/sbin/netstat", "-rn", "-f", "inet"}, {"/usr/sbin/lsof", "-nP", "-iTCP", "-sTCP:LISTEN"}} {
			s, e := command(ctx, c[0], c[1:]...)
			fmt.Fprintf(&b, "$ %s\n%s\n", strings.Join(c, " "), s)
			if e != nil {
				fmt.Fprintf(&b, "observation failed: %v\n", e)
			}
			if b.Len() > outputLimit {
				break
			}
		}
		s := b.String()
		if len(s) > outputLimit {
			s = s[:outputLimit] + "\n[truncated]"
		}
		return s, nil
	default:
		return i.adminInspect(ctx, kind, path)
	}
}
