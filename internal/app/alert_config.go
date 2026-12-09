package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const alertConfigLimit = 128 * 1024

type alertPreferences struct {
	Enabled      bool   `json:"enabled"`
	MinimumLevel string `json:"minimumLevel"`
	Sound        bool   `json:"sound"`
}
type alertDocument struct {
	ProcessPreview       bool             `json:"processPreview"`
	IncludeBrowserHelper bool             `json:"includeBrowserHelper"`
	Version              int              `json:"version"`
	CooldownSeconds      int              `json:"cooldownSeconds"`
	Notifications        alertPreferences `json:"notifications"`
	Rules                []alertRule      `json:"rules"`
}
type alertDocumentState struct {
	Revision string        `json:"revision"`
	Config   alertDocument `json:"config"`
}

// Reject duplicate keys as well as unknown fields: a typo or an ambiguous edit
// must never silently change notification behavior.
func strictAlertJSON(data []byte, destination any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 8 {
			return errors.New("JSON nesting is too deep")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		if delim, ok := token.(json.Delim); ok {
			switch delim {
			case '{':
				keys := map[string]bool{}
				for d.More() {
					key, err := d.Token()
					if err != nil {
						return err
					}
					name, ok := key.(string)
					name = strings.ToLower(name)
					if !ok || keys[name] {
						return errors.New("duplicate or invalid JSON property")
					}
					keys[name] = true
					if err = walk(depth + 1); err != nil {
						return err
					}
				}
			case '[':
				for d.More() {
					if err := walk(depth + 1); err != nil {
						return err
					}
				}
			default:
				return errors.New("invalid JSON delimiter")
			}
			_, err = d.Token()
			return err
		}
		if token == nil {
			return errors.New("null configuration values are not supported; omit optional fields instead")
		}
		return nil
	}
	if err := walk(0); err != nil {
		return fmt.Errorf("invalid rules JSON: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("expected exactly one JSON document")
	}
	d = json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(destination)
}

func decodeAlertDocument(data []byte) (alertDocument, error) {
	var result alertDocument
	if len(data) > alertConfigLimit {
		return result, errors.New("rules file exceeds 128 KiB")
	}
	var raw struct {
		ProcessPreview       bool              `json:"processPreview"`
		IncludeBrowserHelper bool              `json:"includeBrowserHelper"`
		Version              int               `json:"version"`
		CooldownSeconds      *int              `json:"cooldownSeconds"`
		Notifications        json.RawMessage   `json:"notifications"`
		Rules                []json.RawMessage `json:"rules"`
	}
	if err := strictAlertJSON(data, &raw); err != nil {
		return result, err
	}
	if raw.Version != 1 {
		return result, errors.New("rules file must have version: 1")
	}
	if raw.Rules == nil {
		return result, errors.New("rules must be an array (use [] to disable all matching)")
	}
	result = alertDocument{ProcessPreview: raw.ProcessPreview, IncludeBrowserHelper: raw.IncludeBrowserHelper, Version: 1, CooldownSeconds: 30, Notifications: alertPreferences{true, "info", true}, Rules: []alertRule{}}
	if raw.CooldownSeconds != nil {
		result.CooldownSeconds = *raw.CooldownSeconds
	}
	if result.CooldownSeconds < 5 || result.CooldownSeconds > 3600 {
		return result, errors.New("cooldownSeconds must be 5 to 3600")
	}
	if raw.Notifications != nil {
		if err := strictAlertJSON(raw.Notifications, &result.Notifications); err != nil {
			return result, err
		}
	}
	if result.Notifications.MinimumLevel != "info" && result.Notifications.MinimumLevel != "warning" && result.Notifications.MinimumLevel != "critical" {
		return result, errors.New("notifications.minimumLevel must be info, warning or critical")
	}
	for _, item := range raw.Rules {
		rule := alertRule{Mode: "contains", Level: "info", Enabled: true}
		if err := strictAlertJSON(item, &rule); err != nil {
			return result, err
		}
		if strings.TrimSpace(rule.Name) == "" {
			return result, errors.New("rule names cannot be blank")
		}
		result.Rules = append(result.Rules, rule)
	}
	_, err := compileAlertRules(result.Rules)
	return result, err
}

func alertRulesDirectory() (string, error) {
	if directory := os.Getenv("MAVKA_ALERTS_HOME"); directory != "" {
		if !filepath.IsAbs(directory) || filepath.Clean(directory) == "/" {
			return "", errors.New("MAVKA_ALERTS_HOME must be a specific absolute directory")
		}
		return directory, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library/Application Support/mavka-maint"), err
}

func readAlertFile(path string, private bool) ([]byte, error) {
	return readPrivateAlertFile(path, private, alertConfigLimit)
}

func readPrivateAlertFile(path string, private bool, limit int64) ([]byte, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	root, err := openLogDirectory(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if private {
		info, err := root.Stat(".")
		if err != nil {
			return nil, err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != uint32(os.Getuid()) || info.Mode().Perm()&0077 != 0 {
			return nil, errors.New("configuration directory must be owned by you with mode 700")
		}
	}
	f, err := openRepairLeaf(root, filepath.Base(path), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Getuid()) || st.Nlink != 1 || info.Size() > limit || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("state must be your own bounded regular single-link file, not writable by others")
	}
	if private && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("state file must have owner-only permissions (mode 600)")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("state file exceeds its size limit")
	}
	return data, nil
}

func alertRevision(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func readAlertDocument(path string) (alertDocumentState, error) {
	data, err := readAlertFile(path, true)
	if err != nil {
		return alertDocumentState{}, err
	}
	doc, err := decodeAlertDocument(data)
	return alertDocumentState{alertRevision(data), doc}, err
}

func writeAlertDocument(directory string, data []byte, expected string, createOnly bool) (alertDocumentState, error) {
	doc, err := decodeAlertDocument(data)
	if err != nil {
		return alertDocumentState{}, err
	}
	// The fixed state directory is a single leaf under an existing parent.
	// Verify the parent before creating anything; never traverse a symlink.
	parent, err := openLogDirectory(filepath.Dir(directory))
	if err != nil {
		return alertDocumentState{}, err
	}
	err = parent.Mkdir(filepath.Base(directory), 0700)
	parent.Close()
	if err != nil && !errors.Is(err, os.ErrExist) {
		return alertDocumentState{}, err
	}
	root, err := openLogDirectory(directory)
	if err != nil {
		return alertDocumentState{}, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return alertDocumentState{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Getuid()) || info.Mode().Perm()&0077 != 0 {
		return alertDocumentState{}, errors.New("configuration directory must be owned by you with mode 700")
	}
	lock, err := acquire(filepath.Join(directory, "rules.lock"))
	if err != nil {
		return alertDocumentState{}, err
	}
	defer release(lock)
	path := filepath.Join(directory, "rules.json")
	before, err := readAlertFile(path, true)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return alertDocumentState{}, err
	}
	if createOnly && !missing {
		return readAlertDocument(path)
	}
	if expected != "" && (missing || alertRevision(before) != expected) {
		return alertDocumentState{}, errors.New("rules changed since they were loaded; reload before saving (no file was overwritten)")
	}
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return alertDocumentState{}, err
	}
	encoded = append(encoded, '\n')
	temporary, err := os.CreateTemp(directory, ".rules-")
	if err != nil {
		return alertDocumentState{}, err
	}
	defer os.Remove(temporary.Name())
	if _, err = temporary.Write(encoded); err != nil {
		temporary.Close()
		return alertDocumentState{}, err
	}
	if err = temporary.Sync(); err != nil {
		temporary.Close()
		return alertDocumentState{}, err
	}
	if err = temporary.Close(); err != nil {
		return alertDocumentState{}, err
	}
	// Catch editors that do not participate in rules.lock before replacing the
	// file. Atomic rename prevents readers seeing a half-written document.
	current, currentErr := readAlertFile(path, true)
	if missing {
		if !errors.Is(currentErr, os.ErrNotExist) {
			return alertDocumentState{}, errors.New("rules appeared during save; reload before saving")
		}
	} else if currentErr != nil || !bytes.Equal(current, before) {
		return alertDocumentState{}, errors.New("rules changed during save; reload before saving")
	}
	if err = os.Rename(temporary.Name(), path); err != nil {
		return alertDocumentState{}, err
	}
	if err = syncDirectory(directory); err != nil {
		return alertDocumentState{}, err
	}
	return alertDocumentState{alertRevision(encoded), doc}, nil
}

const alertsHelp = `Usage: mavka-maint alerts <command> [options]

  path                         Print the installed app's rules.json path
  show                         Print validated rules as JSON
  validate [--file FILE]        Check a rules file without changing anything
  test [--file FILE] --text TEXT  Test rules on sample text, without reading logs
  apply --file FILE             Validate and atomically install rules.json

validate/apply also accept --stdin; validate --json prints normalized JSON.
apply --expect-revision HASH refuses stale saves. read and init are app helpers:
read emits {revision,config}; init --stdin creates a file only when absent.
Existing files are never replaced by init. Rules files are at most 128 KiB.
The running app checks for changes every 2 seconds and retains active rules
when an edit is invalid. Keep patterns and names free of secret values.
`

func alertsCLI(args []string, input io.Reader, output io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Fprint(output, alertsHelp)
		return nil
	}
	directory, err := alertRulesDirectory()
	if err != nil {
		return err
	}
	path := filepath.Join(directory, "rules.json")
	if args[0] == "path" {
		if len(args) != 1 {
			return errors.New("path takes no options")
		}
		fmt.Fprintln(output, path)
		return nil
	}
	fs := flag.NewFlagSet("alerts "+args[0], flag.ContinueOnError)
	file := fs.String("file", "", "candidate rules file")
	stdin := fs.Bool("stdin", false, "read candidate JSON from stdin")
	asJSON := fs.Bool("json", false, "print normalized JSON")
	expected := fs.String("expect-revision", "", "expected installed file SHA-256")
	sample := fs.String("text", "", "sample text for test")
	if err = fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || (*stdin && *file != "") {
		return errors.New("use options only; --file and --stdin are mutually exclusive")
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	switch args[0] {
	case "read", "show":
		if len(args) != 1 {
			return errors.New("read/show take no options")
		}
		state, err := readAlertDocument(path)
		if err != nil {
			return err
		}
		if args[0] == "read" {
			return encoder.Encode(state)
		}
		return encoder.Encode(state.Config)
	case "validate", "test", "apply", "init":
	default:
		return errors.New("unknown alerts command; run mavka-maint alerts help")
	}
	if (args[0] == "apply" || args[0] == "init") && !*stdin && *file == "" {
		return errors.New("apply/init need --file FILE or --stdin")
	}
	var data []byte
	if *stdin {
		data, err = io.ReadAll(io.LimitReader(input, alertConfigLimit+1))
	} else {
		candidate := *file
		if candidate == "" {
			candidate = path
		}
		data, err = readAlertFile(candidate, candidate == path)
	}
	if err != nil {
		return err
	}
	doc, err := decodeAlertDocument(data)
	if err != nil {
		return err
	}
	switch args[0] {
	case "validate":
		if *asJSON {
			return encoder.Encode(doc)
		}
		fmt.Fprintf(output, "Valid rules: %d; cooldown: %ds.\n", len(doc.Rules), doc.CooldownSeconds)
		return nil
	case "test":
		if len(*sample) > alertLineLimit {
			return errors.New("sample text exceeds 32 KiB")
		}
		rules, _ := compileAlertRules(doc.Rules)
		matches := []map[string]string{}
		for _, rule := range rules {
			if rule.matches([]byte(*sample)) {
				matches = append(matches, map[string]string{"id": rule.ID, "name": rule.Name, "level": rule.Level})
			}
		}
		return encoder.Encode(map[string]any{"matches": matches})
	default:
		state, err := writeAlertDocument(directory, data, *expected, args[0] == "init")
		if err != nil {
			return err
		}
		if *asJSON {
			return encoder.Encode(state)
		}
		fmt.Fprintln(output, "Saved validated rules:", path)
		return nil
	}
}
