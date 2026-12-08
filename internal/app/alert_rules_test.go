package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixtureAlertRules(t *testing.T) []compiledAlertRule {
	t.Helper()
	rules, err := compileAlertRules([]alertRule{
		{ID: "cli", Name: "CLI access", Pattern: "cli|authorization", Mode: "regex", Level: "info", Enabled: true},
		{ID: "export", Name: "Export mentioned", Pattern: "export", Mode: "contains", Level: "critical", Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func appendFixtureLog(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAlertTailerNewLinesSplitRotationAndTruncation(t *testing.T) {
	dir := logFixtureDirectory(t)
	path := filepath.Join(dir, "1Password_rCURRENT.log")
	appendFixtureLog(t, path, "export old history\nCLI unfinished history")
	tailer := alertTailer{scope: dir, cursors: map[alertIdentity]*alertCursor{}}
	rules := fixtureAlertRules(t)
	counts, files, _, err := tailer.scan(rules, true)
	if err != nil || len(counts) != 0 || files != 1 {
		t.Fatalf("baseline: %v %d %v", counts, files, err)
	}
	appendFixtureLog(t, path, " old suffix\nAUTHORI")
	counts, _, _, err = tailer.scan(rules, false)
	if err != nil || len(counts) != 0 {
		t.Fatalf("replayed history or partial line: %v %v", counts, err)
	}
	appendFixtureLog(t, path, "ZATION requested\nexport fixture-secret-value\n")
	counts, _, _, err = tailer.scan(rules, false)
	if err != nil || counts["cli"] != 1 || counts["export"] != 1 {
		t.Fatalf("append: %v %v", counts, err)
	}
	if err = os.Rename(path, filepath.Join(dir, "previous.log")); err != nil {
		t.Fatal(err)
	}
	appendFixtureLog(t, path, "CLI fresh file\n")
	counts, _, _, err = tailer.scan(rules, false)
	if err != nil || counts["cli"] != 1 || counts["export"] != 0 {
		t.Fatalf("rotation duplicated or missed lines: %v %v", counts, err)
	}
	if err = os.WriteFile(path, []byte("export\n"), 0600); err != nil {
		t.Fatal(err)
	}
	counts, _, _, err = tailer.scan(rules, false)
	if err != nil || counts["export"] != 1 {
		t.Fatalf("truncate: %v %v", counts, err)
	}
}

func TestAlertTailerLimitsLinksSecretsAndOversizedLines(t *testing.T) {
	dir, outside := logFixtureDirectory(t), logFixtureDirectory(t)
	secret := filepath.Join(outside, "private")
	appendFixtureLog(t, secret, "export outside fixture\n")
	for _, name := range []string{"password.log", "credentials.log", "secret.log", ".hidden.log", "data.sqlite"} {
		appendFixtureLog(t, filepath.Join(dir, name), "export\n")
	}
	if err := os.Symlink(secret, filepath.Join(dir, "linked.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(secret, filepath.Join(dir, "hardlink.log")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "safe.log")
	appendFixtureLog(t, path, "")
	tailer := alertTailer{scope: dir, cursors: map[alertIdentity]*alertCursor{}}
	rules := fixtureAlertRules(t)
	_, files, _, err := tailer.scan(rules, true)
	if err != nil || files != 1 {
		t.Fatalf("unsafe files included: %d %v", files, err)
	}
	appendFixtureLog(t, path, strings.Repeat("x", alertLineLimit+1)+"export\nCLI\x00secret\nexport safe fixture\n")
	total, skips := 0, 0
	for n := 0; n < 10; n++ {
		counts, _, skipped, err := tailer.scan(rules, false)
		if err != nil {
			t.Fatal(err)
		}
		total += counts["export"]
		skips += skipped
	}
	if total != 1 || skips != 2 {
		t.Fatalf("line limits failed: matches=%d skipped=%d", total, skips)
	}
}

func TestAlertRulesValidationAndNoRawOutput(t *testing.T) {
	rule := alertRule{ID: "test", Name: "Named rule", Pattern: "export", Mode: "contains", Level: "critical", Enabled: true}
	config := alertConfig{Rules: []alertRule{rule}, Sample: "EXPORT fixture-password-value"}
	data, _ := json.Marshal(config)
	var output bytes.Buffer
	if err := alertBackend(context.Background(), true, strings.NewReader(string(data)+"\n"), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"level":"critical"`) || strings.Contains(output.String(), "fixture-password-value") || strings.Contains(output.String(), "Named rule") {
		t.Fatalf("unexpected output: %s", output.String())
	}
	for _, change := range []func(*alertRule){
		func(r *alertRule) { r.Pattern = "" }, func(r *alertRule) { r.Mode = "shell" }, func(r *alertRule) { r.Level = "root" },
		func(r *alertRule) { r.Mode = "regex"; r.Pattern = "(" }, func(r *alertRule) { r.Name = "bad\nname" },
	} {
		invalid := rule
		change(&invalid)
		if _, err := compileAlertRules([]alertRule{invalid}); err == nil {
			t.Fatal("accepted invalid rule")
		}
	}
	if _, err := compileAlertRules([]alertRule{rule, rule}); err == nil {
		t.Fatal("accepted duplicate rule IDs")
	}
	for _, scope := range []string{"/", "/Users", "/tmp/../.ssh", "relative"} {
		if err := validateAlertScope(scope); err == nil {
			t.Fatalf("unsafe scope accepted: %s", scope)
		}
	}
}

func TestAlertStreamIndependentLevelsAndParentDisconnect(t *testing.T) {
	dir := logFixtureDirectory(t)
	path := filepath.Join(dir, "stream.log")
	appendFixtureLog(t, path, "old export\n")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	defer inputReader.Close()
	defer inputWriter.Close()
	defer outputReader.Close()
	done := make(chan error, 1)
	go func() { done <- alertBackend(ctx, false, inputReader, outputWriter); outputWriter.Close() }()
	rules := fixtureAlertRules(t)
	config := alertConfig{Scope: dir, Cooldown: 30, Rules: []alertRule{rules[0].alertRule, rules[1].alertRule}}
	if err := json.NewEncoder(inputWriter).Encode(config); err != nil {
		t.Fatal(err)
	}
	events := make(chan alertEvent, 10)
	go func() {
		defer close(events)
		decoder := json.NewDecoder(outputReader)
		for {
			var event alertEvent
			if decoder.Decode(&event) != nil {
				return
			}
			events <- event
		}
	}()
	select {
	case event := <-events:
		if event.Kind != "ready" {
			t.Fatalf("not ready: %+v", event)
		}
	case <-ctx.Done():
		t.Fatal("ready timeout")
	}
	appendFixtureLog(t, path, "CLI export synthetic secret\n")
	matched := map[string]bool{}
	for len(matched) < 2 {
		select {
		case e := <-events:
			if e.Kind == "match" {
				matched[e.RuleID] = true
			}
		case <-ctx.Done():
			t.Fatal("independent levels timed out")
		}
	}
	inputWriter.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watcher survived parent disconnect")
	}
}
