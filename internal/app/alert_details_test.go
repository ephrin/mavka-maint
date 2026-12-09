package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEvidenceAndSafeCommandSummaries(t *testing.T) {
	// Synthetic marker fixtures: no host timestamps, accounts, item names or values.
	cases := []struct{ line, kind string }{
		{"INFO 2020-01-02T03:04:05.768Z ProcessValidation.swift:550: validateProcessCodeSignatureHasMatchingTeamId(client:) Will validate remote process", "process_validation"},
		{"INFO 2020-01-02T03:04:05Z XPCServer.swift:719: cliClientInfoMatchesConnection(clientInfo:) CLI Request received - validating session type and process identifier", "cli_request"},
		{"XPC.swift:391: verifySignature(auditToken:resultCallback:) Successfully validated the signing information.", "signature_validated"},
		{"XPCServer.swift:489: sendToProcess(_:pid:) Sending message to process (pid: 12345)", "message_to_process"},
		{"cli export password=NEVER_PERSIST_THIS", "keyword_match"},
	}
	for _, c := range cases {
		e := extractLogEvidence("BrowserHelper/1Password_rCURRENT.log", []byte(c.line))
		if e.Kind != c.kind {
			t.Fatalf("wrong evidence: %+v", e)
		}
		if err := validateLogEvidence(&e); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(e)
		if bytes.Contains(data, []byte("NEVER_PERSIST_THIS")) {
			t.Fatal("raw value escaped")
		}
	}
	e := extractLogEvidence("1Password_rCURRENT.log", []byte(cases[0].line))
	if e.LoggedAt != "2020-01-02T03:04:05.768Z" {
		t.Fatal("timestamp missing")
	}
	rules, err := compileAlertRules([]alertRule{{ID: "cli", Name: "CLI mention", Pattern: `\b(cli|authorization)\b`, Mode: "regex", Level: "info", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if rules[0].matches([]byte(cases[0].line)) {
		t.Fatal("client falsely matched CLI")
	}
	if !rules[0].matches([]byte(cases[1].line)) {
		t.Fatal("CLI marker missed")
	}
	for _, cmd := range []string{"/opt/homebrew/bin/op item create password=NEVER_PERSIST_THIS", "op run --env-file=NEVER_PERSIST_THIS -- printenv", "op item get NEVER_PERSIST_THIS --fields password", "op read op://NEVER_PERSIST_THIS", "op --session=NEVER_PERSIST_THIS item list", "op item list --account NEVER_PERSIST_THIS"} {
		s, d := summarizeOP(cmd)
		if strings.Contains(s+d, "NEVER_PERSIST_THIS") {
			t.Fatal("argument leaked", s)
		}
	}
	if s, _ := summarizeOP("op daemon"); s != "" {
		t.Fatal("daemon treated as request")
	}
	s, _ := summarizeOP("/opt/homebrew/bin/op item list --format=json")
	if s != "op item list --format=json" {
		t.Fatal(s)
	}
	b := previewBuffer{limit: 3}
	_, _ = b.Write([]byte("123456"))
	if b.String() != "123" || !b.exceeded {
		t.Fatal("output not bounded")
	}
}
func TestEvidenceGroupedAndReceiptPersists(t *testing.T) {
	dir := logFixtureDirectory(t)
	path := filepath.Join(dir, "1Password_rCURRENT.log")
	appendFixtureLog(t, path, "old CLI\n")
	tailer := alertTailer{scope: dir, cursors: map[alertIdentity]*alertCursor{}}
	rules := fixtureAlertRules(t)
	_, _, _, _ = tailer.scan(rules, true)
	appendFixtureLog(t, path, "CLI Request received SECRET_NOT_SAVED\n")
	counts, _, _, err := tailer.scan(rules, false)
	if err != nil || counts["cli"] != 1 || tailer.evidence["cli"].File != "1Password_rCURRENT.log" {
		t.Fatal("no evidence", err)
	}
	data, _ := json.Marshal(tailer.evidence)
	if bytes.Contains(data, []byte("SECRET_NOT_SAVED")) {
		t.Fatal("raw line escaped")
	}
	state := alertFixtureDirectory(t)
	t.Setenv("MAVKA_ALERTS_HOME", state)
	e := tailer.evidence["cli"]
	event := historyEvent{ID: "00000000-0000-4000-8000-000000000001", Date: time.Now().UTC(), Title: "CLI mention", Level: "info", Count: 1, Detail: "Log match", Source: "Fixture", Kind: "match", Evidence: &e, Notification: "pending"}
	data, _ = json.Marshal(event)
	var out bytes.Buffer
	if err := alertHistoryCLI([]string{"add"}, bytes.NewReader(data), &out); err != nil {
		t.Fatal(err)
	}
	receipt := `{"id":"00000000-0000-4000-8000-000000000001","notification":"in_center"}`
	out.Reset()
	if err := alertHistoryCLI([]string{"notification"}, strings.NewReader(receipt), &out); err != nil {
		t.Fatal(err)
	}
	doc, err := decodeHistory(out.Bytes())
	if err != nil || doc.Events[0].Notification != "in_center" || *doc.Events[0].Evidence != e {
		t.Fatal("receipt/evidence lost", err)
	}
	out.Reset()
	if err := alertHistoryCLI([]string{"clear"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := alertHistoryCLI([]string{"notification"}, strings.NewReader(receipt), &out); err != nil {
		t.Fatal(err)
	}
	doc, err = decodeHistory(out.Bytes())
	if err != nil || len(doc.Events) != 0 {
		t.Fatal("late receipt resurrected cleared event")
	}
}
func TestOptionalHelperScopeRefusesSymlinks(t *testing.T) {
	dir := logFixtureDirectory(t)
	external := logFixtureDirectory(t)
	if err := os.Symlink(external, filepath.Join(dir, "BrowserHelper")); err != nil {
		t.Fatal(err)
	}
	config := alertConfig{Scope: dir, Cooldown: 5, IncludeBrowserHelper: true}
	data, _ := json.Marshal(config)
	data = append(data, '\n')
	var out bytes.Buffer
	if err := alertBackend(context.Background(), false, bytes.NewReader(data), &out); err == nil {
		t.Fatal("followed BrowserHelper symlink")
	}
}
func TestPreviewOptionsDefaultOff(t *testing.T) {
	doc, err := decodeAlertDocument([]byte(`{"version":1,"rules":[]}`))
	if err != nil || doc.ProcessPreview || doc.IncludeBrowserHelper {
		t.Fatal("options not default-off", err)
	}
	doc, err = decodeAlertDocument([]byte(`{"version":1,"rules":[],"processPreview":true,"includeBrowserHelper":true}`))
	if err != nil || !doc.ProcessPreview || !doc.IncludeBrowserHelper {
		t.Fatal("options not configurable", err)
	}
}
