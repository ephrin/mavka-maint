package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const alertReadBudget = 256 * 1024
const alertLineLimit = 32 * 1024

var alertRuleID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

type alertRule struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Pattern       string `json:"pattern"`
	Mode          string `json:"mode"`
	Level         string `json:"level"`
	Enabled       bool   `json:"enabled"`
	CaseSensitive bool   `json:"caseSensitive"`
}

type alertConfig struct {
	Scope                string      `json:"scope"`
	Rules                []alertRule `json:"rules"`
	Cooldown             int         `json:"cooldown"`
	Sample               string      `json:"sample"`
	IncludeBrowserHelper bool        `json:"includeBrowserHelper"`
}

type compiledAlertRule struct {
	alertRule
	re     *regexp.Regexp
	needle string
}

func compileAlertRules(rules []alertRule) ([]compiledAlertRule, error) {
	if len(rules) > 50 {
		return nil, errors.New("at most 50 rules are allowed")
	}
	seen := map[string]bool{}
	result := []compiledAlertRule{}
	for n, rule := range rules {
		if !alertRuleID.MatchString(rule.ID) || seen[rule.ID] {
			return nil, fmt.Errorf("rule %d needs a unique identifier", n+1)
		}
		seen[rule.ID] = true
		if len(rule.Name) == 0 || len(rule.Name) > 160 || strings.IndexFunc(rule.Name, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("rule %d needs a short name without control characters", n+1)
		}
		if strings.TrimSpace(rule.Pattern) == "" || len(rule.Pattern) > 256 || !utf8.ValidString(rule.Pattern) {
			return nil, fmt.Errorf("rule %d needs a pattern of 1 to 256 bytes", n+1)
		}
		if rule.Level != "info" && rule.Level != "warning" && rule.Level != "critical" {
			return nil, fmt.Errorf("rule %d has an unknown alert level", n+1)
		}
		c := compiledAlertRule{alertRule: rule, needle: rule.Pattern}
		switch rule.Mode {
		case "contains":
			if !rule.CaseSensitive {
				c.needle = strings.ToLower(c.needle)
			}
		case "regex":
			pattern := rule.Pattern
			if !rule.CaseSensitive {
				pattern = "(?i)" + pattern
			}
			var err error
			c.re, err = regexp.Compile(pattern)
			if err != nil {
				return nil, fmt.Errorf("rule %d has an invalid Go/RE2 regular expression", n+1)
			}
		default:
			return nil, fmt.Errorf("rule %d must use contains or regex", n+1)
		}
		if rule.Enabled {
			result = append(result, c)
		}
	}
	return result, nil
}

func (r compiledAlertRule) matches(line []byte) bool {
	if r.re != nil {
		return r.re.Match(line)
	}
	s := string(line)
	if !r.CaseSensitive {
		s = strings.ToLower(s)
	}
	return strings.Contains(s, r.needle)
}

type alertEvent struct {
	Kind     string       `json:"kind"`
	Time     string       `json:"time"`
	RuleID   string       `json:"ruleID,omitempty"`
	Level    string       `json:"level,omitempty"`
	Count    int          `json:"count,omitempty"`
	Files    int          `json:"files,omitempty"`
	Message  string       `json:"message,omitempty"`
	Evidence *logEvidence `json:"evidence,omitempty"`
}

// One bounded JSON line configures the child. Keeping stdin open ties the child
// lifetime to the GUI: EOF cancels monitoring even when the parent crashes.
func alertBackend(ctx context.Context, test bool, input io.Reader, output io.Writer) error {
	r := bufio.NewReaderSize(input, 128*1024)
	line, err := r.ReadSlice('\n')
	if err != nil {
		return errors.New("expected one JSON line smaller than 128 KiB")
	}
	var config alertConfig
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&config); err != nil {
		return errors.New("invalid alert configuration JSON")
	}
	if err = decoder.Decode(new(any)); err != io.EOF {
		return errors.New("configuration must contain one JSON object")
	}
	rules, err := compileAlertRules(config.Rules)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	emit := func(e alertEvent) error {
		e.Time = time.Now().UTC().Format(time.RFC3339)
		return encoder.Encode(e)
	}
	if test {
		if len(config.Sample) > alertLineLimit {
			return errors.New("test text exceeds 32 KiB")
		}
		for _, rule := range rules {
			if rule.matches([]byte(config.Sample)) {
				if err = emit(alertEvent{Kind: "match", RuleID: rule.ID, Level: rule.Level, Count: 1}); err != nil {
					return err
				}
			}
		}
		return emit(alertEvent{Kind: "complete"})
	}
	if config.Cooldown < 5 || config.Cooldown > 3600 {
		return errors.New("alert cooldown must be 5 to 3600 seconds")
	}
	if err = validateAlertScope(config.Scope); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	go func() { _, _ = io.Copy(io.Discard, io.LimitReader(r, 1)); cancel() }()
	tailer := alertTailer{scope: config.Scope, cursors: map[alertIdentity]*alertCursor{}}
	tailers := []*alertTailer{&tailer}
	if config.IncludeBrowserHelper {
		tailer.budget = alertReadBudget / 2
		tailers = append(tailers, &alertTailer{scope: filepath.Join(config.Scope, "BrowserHelper"), cursors: map[alertIdentity]*alertCursor{}, budget: alertReadBudget / 2, prefix: "BrowserHelper/"})
	}
	scan := func(baseline bool) (map[string]int, int, int, error) {
		counts := map[string]int{}
		files, skipped := 0, 0
		for _, t := range tailers {
			c, f, s, e := t.scan(rules, baseline)
			if e != nil {
				return nil, 0, 0, e
			}
			files += f
			skipped += s
			for id, n := range c {
				counts[id] += n
			}
		}
		return counts, files, skipped, nil
	}
	_, files, _, err := scan(true)
	if err != nil {
		return errors.New("cannot read the selected log folder; check folder selection and macOS access permissions")
	}
	if err = emit(alertEvent{Kind: "ready", Files: files}); err != nil {
		return err
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	pending := map[string]int{}
	evidence := map[string]logEvidence{}
	last := map[string]time.Time{}
	lastHeartbeat := time.Now()
	for {
		select {
		case <-ctx.Done():
			return emit(alertEvent{Kind: "complete"})
		case now := <-ticker.C:
			counts, files, skipped, scanErr := scan(false)
			if scanErr != nil {
				return errors.New("monitoring stopped: log-folder access was lost or the inspection limit was exceeded")
			}
			if skipped > 0 {
				if err = emit(alertEvent{Kind: "notice", Count: skipped, Message: "Oversized or binary log lines were skipped."}); err != nil {
					return err
				}
			}
			for _, t := range tailers {
				for id, e := range t.evidence {
					evidence[id] = e
				}
			}
			for id, count := range counts {
				pending[id] += count
			}
			for _, rule := range rules {
				if pending[rule.ID] > 0 && now.Sub(last[rule.ID]) >= time.Duration(config.Cooldown)*time.Second {
					sample := evidence[rule.ID]
					if err = emit(alertEvent{Kind: "match", RuleID: rule.ID, Level: rule.Level, Count: pending[rule.ID], Evidence: &sample}); err != nil {
						return err
					}
					pending[rule.ID] = 0
					last[rule.ID] = now
				}
			}
			if now.Sub(lastHeartbeat) >= 15*time.Second {
				if err = emit(alertEvent{Kind: "heartbeat", Files: files}); err != nil {
					return err
				}
				lastHeartbeat = now
			}
		}
	}
}

func validateAlertScope(scope string) error {
	if !filepath.IsAbs(scope) {
		return errors.New("choose an absolute log folder")
	}
	home, _ := os.UserHomeDir()
	for _, broad := range []string{"/", "/Users", "/Volumes", "/System", "/Library", "/private", "/private/var", "/private/tmp", home, filepath.Join(home, "Library")} {
		if filepath.Clean(scope) == broad {
			return errors.New("choose a specific log folder, not a whole home or system directory")
		}
	}
	for _, part := range strings.Split(scope, "/") {
		lower := strings.ToLower(part)
		if strings.HasPrefix(part, ".") || strings.Contains(lower, "keychain") || strings.Contains(lower, "vault") || strings.Contains(lower, "credential") {
			return errors.New("hidden folders, credential stores and vaults are excluded; choose only diagnostic logs")
		}
	}
	return nil
}

type alertIdentity struct{ device, inode uint64 }
type alertCursor struct {
	offset  int64
	partial []byte
	discard bool
}
type alertTailer struct {
	scope    string
	cursors  map[alertIdentity]*alertCursor
	evidence map[string]logEvidence
	budget   int
	prefix   string
}

func alertLogName(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, ".") || !strings.HasSuffix(n, ".log") {
		return false
	}
	for _, secret := range []string{"secret", "credential", "token", "private_key", "id_rsa", "id_ed25519", "passwd"} {
		if strings.Contains(n, secret) {
			return false
		}
	}
	return !strings.Contains(strings.ReplaceAll(n, "1password", ""), "password")
}

// Raw bytes stay inside this deterministic matcher. Only counts and allowlisted
// evidence metadata leave it. Startup establishes EOF cursors; old lines are not replayed.
func (t *alertTailer) scan(rules []compiledAlertRule, baseline bool) (map[string]int, int, int, error) {
	counts := map[string]int{}
	t.evidence = map[string]logEvidence{}
	root, err := openLogDirectory(t.scope)
	if err != nil {
		return nil, 0, 0, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, 0, 0, err
	}
	entries, err := dir.ReadDir(logWatchEntryLimit + 1)
	dir.Close()
	if err != nil && err != io.EOF {
		return nil, 0, 0, err
	}
	if len(entries) > logWatchEntryLimit {
		return nil, 0, 0, errors.New("too many directory entries")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	seen := map[alertIdentity]*alertCursor{}
	budget := t.budget
	if budget == 0 {
		budget = alertReadBudget
	}
	files, skipped := 0, 0
	perFileBudget := budget / max(1, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !alertLogName(name) {
			continue
		}
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, 0, 0, err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Getuid()) {
			continue
		}
		f, err := openRepairLeaf(root, name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, 0, 0, err
		}
		opened, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, 0, 0, err
		}
		openedStat := opened.Sys().(*syscall.Stat_t)
		if openedStat.Nlink != 1 || openedStat.Uid != uint32(os.Getuid()) {
			f.Close()
			continue
		}
		identity := alertIdentity{uint64(openedStat.Dev), uint64(openedStat.Ino)}
		cursor := t.cursors[identity]
		if cursor == nil {
			cursor = &alertCursor{}
		}
		seen[identity] = cursor
		files++
		if baseline {
			cursor.offset = opened.Size()
			if cursor.offset > 0 {
				var last [1]byte
				if _, err = f.ReadAt(last[:], cursor.offset-1); err != nil && err != io.EOF {
					f.Close()
					return nil, 0, 0, err
				}
				cursor.discard = last[0] != '\n'
			}
		} else {
			if opened.Size() < cursor.offset {
				*cursor = alertCursor{}
			}
			available := opened.Size() - cursor.offset
			if available > int64(perFileBudget) {
				available = int64(perFileBudget)
			}
			if available > int64(budget) {
				available = int64(budget)
			}
			if available > 0 {
				data := make([]byte, int(available))
				n, readErr := f.ReadAt(data, cursor.offset)
				if readErr != nil && readErr != io.EOF {
					f.Close()
					return nil, 0, 0, readErr
				}
				cursor.offset += int64(n)
				budget -= n
				skipped += cursor.consume(data[:n], rules, counts, func(id string, line []byte) { t.evidence[id] = extractLogEvidence(t.prefix+name, line) })
			}
		}
		f.Close()
	}
	t.cursors = seen
	return counts, files, skipped, nil
}

func (c *alertCursor) consume(data []byte, rules []compiledAlertRule, counts map[string]int, matched ...func(string, []byte)) int {
	skipped := 0
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		part := data
		if i >= 0 {
			part = data[:i]
		}
		if !c.discard {
			if len(c.partial)+len(part) > alertLineLimit || bytes.IndexByte(part, 0) >= 0 {
				c.partial = nil
				c.discard = true
				skipped++
			} else {
				c.partial = append(c.partial, part...)
			}
		}
		if i < 0 {
			break
		}
		if !c.discard {
			for _, rule := range rules {
				if rule.matches(c.partial) {
					counts[rule.ID]++
					if len(matched) > 0 {
						matched[0](rule.ID, c.partial)
					}
				}
			}
		}
		c.partial = nil
		c.discard = false
		data = data[i+1:]
	}
	return skipped
}
