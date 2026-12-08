package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const minimalAlertJSON = `{"version":1,"rules":[{"id":"export","name":"Export mentioned","pattern":"export","level":"critical"}]}`

func alertFixtureDirectory(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAlertDocumentDefaultsAndValidation(t *testing.T) {
	doc, err := decodeAlertDocument([]byte(minimalAlertJSON))
	if err != nil {
		t.Fatal(err)
	}
	if doc.CooldownSeconds != 30 || !doc.Notifications.Enabled || !doc.Notifications.Sound || doc.Notifications.MinimumLevel != "info" || !doc.Rules[0].Enabled || doc.Rules[0].CaseSensitive || doc.Rules[0].Mode != "contains" {
		t.Fatalf("wrong defaults: %+v", doc)
	}
	valid := []string{`{"version":1,"rules":[]}`, `{"version":1,"notifications":{"sound":false},"cooldownSeconds":3600,"rules":[]}`}
	for _, data := range valid {
		if _, err := decodeAlertDocument([]byte(data)); err != nil {
			t.Fatalf("%s: %v", data, err)
		}
	}
	invalid := []string{
		`{"version":2,"rules":[]}`, `{"version":1}`, `{"version":1,"rules":null}`,
		`{"version":1,"rules":[],"scope":"/"}`, `{"version":1,"version":1,"rules":[]}`,
		`{"version":1,"Version":1,"rules":[]}`, `{"version":1,"rules":[]} {}`,
		`{"version":1,"rules":[],"notifications":{"sound":null}}`,
		`{"version":1,"rules":[],"notifications":{"sound":true,"sound":false}}`,
		`{"version":1,"rules":[],"notifications":{"shell":"exec"}}`,
		`{"version":1,"rules":[],"cooldownSeconds":4}`, `{"version":1,"rules":[],"cooldownSeconds":3601}`,
		`{"version":1,"rules":[],"notifications":{"minimumLevel":"fatal"}}`,
		`{"version":1,"rules":[{"id":"x","name":"x","pattern":"[","mode":"regex","enabled":false}]}`,
		`{"version":1,"rules":[{"id":"x","name":" ","pattern":"x"}]}`,
		`{"version":1,"rules":[{"id":"x","name":"x","pattern":"x","enabled":"false"}]}`,
		`{"version":1,"rules":[{"id":"x","name":"x","pattern":"x","command":"run"}]}`,
	}
	for _, data := range invalid {
		if _, err := decodeAlertDocument([]byte(data)); err == nil {
			t.Errorf("accepted invalid configuration: %s", data)
		}
	}
	if _, err := decodeAlertDocument(bytes.Repeat([]byte(" "), alertConfigLimit+1)); err == nil {
		t.Error("accepted oversized input")
	}
}

func TestAlertFileMigrationAndStaleSave(t *testing.T) {
	directory := filepath.Join(alertFixtureDirectory(t), "settings")
	initial, err := writeAlertDocument(directory, []byte(minimalAlertJSON), "", true)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "rules.json")
	for name, mode := range map[string]os.FileMode{directory: 0700, path: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("wrong private permissions for %s: %v", name, err)
		}
	}
	second, err := writeAlertDocument(directory, []byte(`{"version":1,"rules":[]}`), "", true)
	if err != nil || second.Revision != initial.Revision || len(second.Config.Rules) != 1 {
		t.Fatalf("init overwrote existing config: %+v %v", second, err)
	}
	before, _ := os.ReadFile(path)
	if _, err := writeAlertDocument(directory, []byte(`{"version":9,"rules":[]}`), "", false); err == nil {
		t.Fatal("invalid apply succeeded")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("invalid apply changed the file")
	}
	updated, err := writeAlertDocument(directory, []byte(`{"version":1,"rules":[]}`), initial.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writeAlertDocument(directory, []byte(minimalAlertJSON), initial.Revision, false); err == nil {
		t.Fatal("stale write succeeded")
	}
	actual, err := readAlertDocument(path)
	if err != nil || actual.Revision != updated.Revision || len(actual.Config.Rules) != 0 {
		t.Fatalf("stale write replaced config: %+v %v", actual, err)
	}
	if err = os.WriteFile(path, []byte("invalid JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = writeAlertDocument(directory, []byte(minimalAlertJSON), "", true); err == nil {
		t.Fatal("init overwrote invalid existing config")
	}
	after, _ = os.ReadFile(path)
	if string(after) != "invalid JSON" {
		t.Fatal("invalid existing file changed")
	}
	if _, err = writeAlertDocument(directory, []byte(minimalAlertJSON), "", false); err != nil {
		t.Fatalf("explicit apply must repair invalid JSON: %v", err)
	}
}

func TestAlertFileRejectsUnsafeSources(t *testing.T) {
	dir := alertFixtureDirectory(t)
	path := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(path, []byte(minimalAlertJSON), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readAlertFile(link, false); err == nil {
		t.Error("read symlink")
	}
	hard := filepath.Join(dir, "hard.json")
	if err := os.Link(path, hard); err != nil {
		t.Fatal(err)
	}
	if _, err := readAlertFile(path, false); err == nil {
		t.Error("read hard link")
	}
	os.Remove(hard)
	os.Chmod(path, 0644)
	if _, err := readAlertDocument(path); err == nil {
		t.Error("accepted public installed rules")
	}
	if _, err := readAlertFile(path, false); err != nil {
		t.Errorf("read-only candidate should be accepted: %v", err)
	}
	os.Chmod(path, 0666)
	if _, err := readAlertFile(path, false); err == nil {
		t.Error("accepted writable candidate")
	}
	os.Chmod(path, 0600)
	os.Chmod(dir, 0755)
	if _, err := readAlertDocument(path); err == nil {
		t.Error("accepted non-private state directory")
	}
	os.Chmod(dir, 0700)
	parentLink := filepath.Join(alertFixtureDirectory(t), "linked")
	os.Symlink(dir, parentLink)
	if _, err := readAlertFile(filepath.Join(parentLink, "rules.json"), false); err == nil {
		t.Error("read through ancestor symlink")
	}
	if _, err := writeAlertDocument(filepath.Join(parentLink, "new"), []byte(minimalAlertJSON), "", false); err == nil {
		t.Error("created state through symlink")
	}
	if _, err := os.Stat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
		t.Error("unsafe parent caused a write")
	}
}

func TestAlertsCLIWithoutUI(t *testing.T) {
	dir := alertFixtureDirectory(t)
	t.Setenv("MAVKA_ALERTS_HOME", dir)
	var out bytes.Buffer
	run := func(args []string, input string) error {
		out.Reset()
		return alertsCLI(args, strings.NewReader(input), &out)
	}
	if err := run([]string{"apply", "--stdin", "--json"}, minimalAlertJSON); err != nil {
		t.Fatal(err)
	}
	var state alertDocumentState
	if err := json.Unmarshal(out.Bytes(), &state); err != nil || state.Revision == "" {
		t.Fatalf("missing revision: %v", err)
	}
	if err := run([]string{"validate"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"test", "--text", "sensitive-sample EXPORT event"}, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"critical"`) || strings.Contains(out.String(), "sensitive-sample") {
		t.Fatalf("wrong match result: %s", &out)
	}
	if err := run([]string{"test", "--stdin", "--text", "export"}, `{"version":1,"rules":[{"id":"x","name":"x","pattern":"export","enabled":false}]}`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), `"id"`) {
		t.Error("disabled rule matched")
	}
	if err := run([]string{"validate", "--stdin"}, `{"version":1,"rules":[],"bookmark":"x"}`); err == nil {
		t.Error("scope settings accepted")
	}
	if err := run([]string{"apply", "--stdin", "--expect-revision", "old"}, minimalAlertJSON); err == nil {
		t.Error("CLI stale save accepted")
	}
}
