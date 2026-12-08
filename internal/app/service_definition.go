package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

type serviceSpec struct {
	Label     string
	Program   string
	Arguments []string
	RunAtLoad bool
}
type serviceState struct {
	Configuration string `json:"configuration_sha256"`
	State         string `json:"state"`
	PID           int    `json:"pid"`
	Runs          int    `json:"runs"`
	Exit          int    `json:"last_exit"`
	ExitKnown     bool   `json:"exit_known"`
	Override      string `json:"enabled_override"`
}
type servicePlan struct {
	Label           string       `json:"label"`
	Before          serviceState `json:"before"`
	Executable      string       `json:"executable"`
	ExecutableState fileState    `json:"executable_state"`
}
type plistNode struct {
	XMLName xml.Name
	Text    string      `xml:",chardata"`
	Nodes   []plistNode `xml:",any"`
}

func validServiceLabel(label string) bool {
	return serviceLabel.MatchString(label) && !strings.HasPrefix(strings.ToLower(label), "com.apple.")
}
func serviceTarget(label string) string { return fmt.Sprintf("gui/%d/%s", os.Getuid(), label) }
func plainServiceValue(s string) bool {
	return s != "" && len(s) <= 4096 && !strings.ContainsAny(s, "{}") && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Deliberately narrow XML schema. No automatic activation, environment injection,
// shell text supplied by the model, or unknown launchd settings are accepted.
func parseServicePlist(b []byte, label string) (serviceSpec, error) {
	var spec serviceSpec
	var root plistNode
	d := xml.NewDecoder(bytes.NewReader(b))
	if err := d.Decode(&root); err != nil {
		return spec, fmt.Errorf("an XML service plist is required: %w", err)
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return spec, errors.New("invalid plist tail")
		}
		if text, ok := tok.(xml.CharData); ok && strings.TrimSpace(string(text)) == "" {
			continue
		}
		return spec, errors.New("unexpected content after plist")
	}
	if root.XMLName.Local != "plist" || len(root.Nodes) != 1 || root.Nodes[0].XMLName.Local != "dict" {
		return spec, errors.New("expected one plist dictionary")
	}
	nodes := root.Nodes[0].Nodes
	if len(nodes)%2 != 0 {
		return spec, errors.New("invalid plist dictionary")
	}
	seen := map[string]bool{}
	for n := 0; n < len(nodes); n += 2 {
		key, v := nodes[n], nodes[n+1]
		if key.XMLName.Local != "key" || len(key.Nodes) != 0 || seen[key.Text] {
			return spec, errors.New("invalid/duplicate plist key")
		}
		seen[key.Text] = true
		switch key.Text {
		case "Label", "Program":
			if v.XMLName.Local != "string" || len(v.Nodes) != 0 || !plainServiceValue(v.Text) {
				return spec, errors.New("invalid service label/program")
			}
			if key.Text == "Label" {
				spec.Label = v.Text
			} else {
				spec.Program = v.Text
			}
		case "ProgramArguments":
			if v.XMLName.Local != "array" || len(v.Nodes) == 0 || len(v.Nodes) > 32 {
				return spec, errors.New("expected 1..32 fixed program arguments")
			}
			for _, arg := range v.Nodes {
				if arg.XMLName.Local != "string" || len(arg.Nodes) != 0 || !plainServiceValue(arg.Text) {
					return spec, errors.New("unsupported program argument")
				}
				spec.Arguments = append(spec.Arguments, arg.Text)
			}
		case "KeepAlive", "RunAtLoad":
			if len(v.Nodes) != 0 || strings.TrimSpace(v.Text) != "" || (v.XMLName.Local != "true" && v.XMLName.Local != "false") {
				return spec, errors.New("expected boolean launch condition")
			}
			if key.Text == "KeepAlive" && v.XMLName.Local != "false" {
				return spec, errors.New("KeepAlive services cannot be restored to stopped reliably; restart refused")
			}
			if key.Text == "RunAtLoad" {
				spec.RunAtLoad = v.XMLName.Local == "true"
			}
		default:
			return spec, fmt.Errorf("unsupported launchd setting %q; only Label, Program, ProgramArguments, RunAtLoad and KeepAlive=false are supported", key.Text)
		}
	}
	if !validServiceLabel(label) || spec.Label != label {
		return spec, errors.New("plist label must match the exact non-Apple --service selection")
	}
	if spec.Program == "" && len(spec.Arguments) > 0 {
		spec.Program = spec.Arguments[0]
	}
	if spec.Program == "" || !filepath.IsAbs(spec.Program) {
		return spec, errors.New("service program must be an absolute existing executable")
	}
	if len(spec.Arguments) == 0 {
		spec.Arguments = []string{spec.Program}
	}
	return spec, nil
}

// launchctl print is not a stable API. This strict, tested parser refuses unknown
// top-level structure and activation properties rather than guessing job state.
func parseServicePrint(raw, target string, spec serviceSpec, plistPath, override string) (serviceState, error) {
	var s serviceState
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) < 3 || lines[0] != target+" = {" || lines[len(lines)-1] != "}" {
		return s, errors.New("unrecognized launchctl service output")
	}
	fields := map[string]string{}
	for n := 1; n < len(lines)-1; n++ {
		line := lines[n]
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "\t\t") {
			return s, errors.New("unrecognized launchctl indentation")
		}
		key, val, ok := strings.Cut(line[1:], " = ")
		if !ok {
			return s, errors.New("unrecognized launchctl field")
		}
		if _, found := fields[key]; found {
			return s, errors.New("duplicate launchctl field")
		}
		if val == "{" {
			var block []string
			closed := false
			for n++; n < len(lines)-1; n++ {
				if lines[n] == "\t}" {
					closed = true
					break
				}
				if !strings.HasPrefix(lines[n], "\t\t") {
					return s, errors.New("unrecognized launchctl block")
				}
				block = append(block, lines[n][2:])
			}
			if !closed {
				return s, errors.New("unterminated launchctl block")
			}
			val = strings.Join(block, "\n")
		}
		fields[key] = val
	}
	stable := map[string]string{}
	stableKeys := strings.Fields("path type program domain asid")
	stableKeys = append(stableKeys, "arguments", "inherited environment", "default environment", "environment", "minimum runtime", "exit timeout", "spawn type", "jetsam priority", "jetsam memory limit (active)", "jetsam memory limit (inactive)", "jetsamproperties category", "jetsam thread limit", "cpumon", "sanitizer flags", "properties")
	allowed := map[string]bool{}
	for _, k := range stableKeys {
		allowed[k] = true
		if v, ok := fields[k]; ok {
			stable[k] = v
		}
	}
	for _, k := range []string{"active count", "state", "runs", "pid", "immediate reason", "forks", "execs", "initialized", "trampolined", "started suspended", "proxy started suspended", "checked allocations", "checked allocations reason", "checked allocations flags", "last exit code", "last terminating signal", "resource coalition", "jetsam coalition"} {
		allowed[k] = true
	}
	for k := range fields {
		if !allowed[k] {
			return s, fmt.Errorf("unsupported launchctl field %q; refusing service mutation", k)
		}
	}
	for _, name := range []string{"resource coalition", "jetsam coalition"} {
		var identity []string
		for _, line := range strings.Split(fields[name], "\n") {
			if strings.HasPrefix(line, "ID = ") || strings.HasPrefix(line, "name = ") || strings.HasPrefix(line, "type = ") {
				identity = append(identity, line)
			}
		}
		if len(identity) != 3 {
			return s, errors.New("service instance identity unavailable")
		}
		stable[name] = strings.Join(identity, "\n")
	}
	if fields["type"] != "LaunchAgent" || fields["path"] != plistPath || fields["program"] != spec.Program || !reflect.DeepEqual(strings.Split(fields["arguments"], "\n"), spec.Arguments) {
		return s, errors.New("loaded service definition does not match the selected plist")
	}
	properties := strings.Split(fields["properties"], " | ")
	runAtLoad := false
	for _, prop := range properties {
		switch prop {
		case "runatload":
			runAtLoad = true
		case "inferred program", "":
		default:
			return s, fmt.Errorf("unsupported loaded service property %q", prop)
		}
	}
	if runAtLoad != spec.RunAtLoad {
		return s, errors.New("loaded activation settings differ from the plist")
	}
	if override != "default" && override != "enabled" {
		return s, errors.New("service is disabled or its enable state is unknown")
	}
	stable["enabled override"] = override
	b, _ := json.Marshal(stable)
	s.Configuration = hashBytes(b)
	s.Override = override
	s.State = fields["state"]
	var err error
	s.Runs, err = strconv.Atoi(fields["runs"])
	if err != nil || s.Runs < 1 {
		return s, errors.New("service has no recognized prior run")
	}
	if v, ok := fields["pid"]; ok {
		s.PID, err = strconv.Atoi(v)
		if err != nil || s.PID < 1 {
			return s, errors.New("invalid service PID")
		}
	}
	if v, ok := fields["last exit code"]; ok {
		s.Exit, err = strconv.Atoi(v)
		s.ExitKnown = err == nil
	}
	if (s.State == "not running" && s.PID != 0) || (s.State == "running" && s.PID == 0) {
		return s, errors.New("inconsistent service state")
	}
	return s, nil
}

func parseServiceOverride(raw, label string) (string, error) {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "disabled services = {" || strings.TrimSpace(lines[len(lines)-1]) != "}" {
		return "", errors.New("unrecognized disabled-service output")
	}
	result := "default"
	seen := map[string]bool{}
	for _, line := range lines[1 : len(lines)-1] {
		name, value, ok := strings.Cut(strings.TrimSpace(line), " => ")
		if !ok {
			return "", errors.New("invalid service enable entry")
		}
		name, err := strconv.Unquote(name)
		if err != nil || seen[name] {
			return "", errors.New("invalid/duplicate enable label")
		}
		seen[name] = true
		switch value {
		case "enabled", "false":
			value = "enabled"
		case "disabled", "true":
			value = "disabled"
		default:
			return "", errors.New("unknown service enable value")
		}
		if name == label {
			result = value
		}
	}
	return result, nil
}

// Private bounded output: unlike human diagnostic output, fingerprints must
// include exact configuration values. Raw launchctl data is never sent to Qwen.
func launchServiceCommand(ctx context.Context, args ...string) (string, error) {
	timeout := 8 * time.Second
	// launchd normally throttles successive starts for at least ten seconds.
	// Keep this bounded while allowing the existing launch policy to take effect.
	if len(args) > 0 && args[0] == "kickstart" {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	wrapped, err := diagnosticCommand("/bin/launchctl", args...)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, wrapped.Path, wrapped.Args[1:]...)
	cmd.Env = wrapped.Env
	cmd.WaitDelay = time.Second
	var out serviceBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err = cmd.Run()
	if out.overflow {
		return "", errors.New("service output exceeded 64 KiB; refusing incomplete state")
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("launchctl %s unavailable: %w", args[0], err)
	}
	return out.String(), nil
}

type serviceBuffer struct {
	bytes.Buffer
	overflow bool
}

func (b *serviceBuffer) Write(p []byte) (int, error) {
	n := len(p)
	left := 65536 - b.Len()
	if left > 0 {
		if left > n {
			left = n
		}
		b.Buffer.Write(p[:left])
	}
	if n > left {
		b.overflow = true
	}
	return n, nil
}

type serviceController interface {
	observe(context.Context, serviceSpec, string) (serviceState, error)
	start(context.Context, string) (int, error)
	stop(context.Context, string) error
}
type launchdController struct{}

func (launchdController) observe(ctx context.Context, spec serviceSpec, path string) (serviceState, error) {
	raw, err := launchServiceCommand(ctx, "print-disabled", fmt.Sprintf("gui/%d", os.Getuid()))
	if err != nil {
		return serviceState{}, err
	}
	override, err := parseServiceOverride(raw, spec.Label)
	if err != nil {
		return serviceState{}, err
	}
	raw, err = launchServiceCommand(ctx, "print", serviceTarget(spec.Label))
	if err != nil {
		return serviceState{}, err
	}
	return parseServicePrint(raw, serviceTarget(spec.Label), spec, path, override)
}
func (launchdController) start(ctx context.Context, label string) (int, error) {
	if !validServiceLabel(label) {
		return 0, errors.New("invalid service label")
	}
	s, err := launchServiceCommand(ctx, "kickstart", "-p", serviceTarget(label))
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || pid < 1 {
		return 0, errors.New("launchctl returned no reliable PID")
	}
	return pid, nil
}
func (launchdController) stop(ctx context.Context, label string) error {
	if !validServiceLabel(label) {
		return errors.New("invalid service label")
	}
	_, err := launchServiceCommand(ctx, "kill", "SIGTERM", serviceTarget(label))
	return err
}

func executableSnapshot(program string) (string, fileState, error) {
	var state fileState
	path, err := filepath.EvalSymlinks(program)
	if err != nil {
		return "", state, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", state, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", state, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	const limit = 256 * 1024 * 1024
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || (st.Uid != 0 && st.Uid != uint32(os.Getuid())) || info.Mode().Perm()&0022 != 0 || info.Mode().Perm()&0111 == 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || info.Size() > limit {
		return "", state, errors.New("service executable must be a trusted-owner regular executable <=256 MiB, without shared write or special bits")
	}
	state, err = stateOf(info)
	if err != nil {
		return "", state, err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, limit+1))
	if err != nil || n > limit {
		return "", state, errors.New("cannot fingerprint service executable")
	}
	after, err := f.Stat()
	if err != nil {
		return "", state, err
	}
	s, err := stateOf(after)
	if err != nil || !state.matches(s) {
		return "", state, errors.New("service executable changed while hashing")
	}
	state.Hash = hex.EncodeToString(h.Sum(nil))
	return path, state, nil
}
