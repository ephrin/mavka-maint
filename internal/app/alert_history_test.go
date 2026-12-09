package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEventHistoryPersistsBoundsAndClears(t *testing.T) {
	dir := alertFixtureDirectory(t)
	t.Setenv("MAVKA_ALERTS_HOME", dir)
	event := historyEvent{ID: "00000000-0000-4000-8000-000000000001", Date: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), Title: "CLI authorization", Level: "info", Count: 1, Detail: "A new log line matched this rule.", Source: "Demo logs", Kind: "match"}
	call := func(action string, e historyEvent) historyDocument {
		t.Helper()
		data, _ := json.Marshal(e)
		var out bytes.Buffer
		if err := alertHistoryCLI([]string{action}, bytes.NewReader(data), &out); err != nil {
			t.Fatal(err)
		}
		var doc historyDocument
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	if len(call("read", event).Events) != 0 {
		t.Fatal("missing history not empty")
	}
	doc := historyDocument{Version: 1, Events: []historyEvent{}}
	for i := 0; i < 500; i++ {
		e := event
		e.Date = e.Date.Add(-time.Duration(i+1) * time.Second)
		doc.Events = append(doc.Events, e)
	}
	for i := range doc.Events {
		doc.Events[i].ID = fmt.Sprintf("%08x-0000-4000-8000-%012x", i+1, i+1)
	}
	data, _ := json.Marshal(doc)
	path := filepath.Join(dir, "events.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got := call("add", event)
	if len(got.Events) != 500 || got.Events[0].ID != event.ID {
		t.Fatal("newest-first bound failed")
	}
	if len(call("add", event).Events) != 500 {
		t.Fatal("duplicate append grew history")
	}
	loaded := call("read", event)
	if loaded.Events[0] != event {
		t.Fatal("event did not survive reload")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("history not private")
	}
	if len(call("clear", event).Events) != 0 || len(call("read", event).Events) != 0 {
		t.Fatal("clear did not persist")
	}
}
func TestEventHistoryRejectsCorruptionAndUnsafeFiles(t *testing.T) {
	if _, err := decodeHistory([]byte{}); err == nil {
		t.Fatal("accepted a truncated empty archive")
	}
	dir := alertFixtureDirectory(t)
	t.Setenv("MAVKA_ALERTS_HOME", dir)
	path := filepath.Join(dir, "events.json")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := alertHistoryCLI([]string{"read"}, strings.NewReader(""), &out); err == nil {
		t.Fatal("read corrupt history")
	}
	validEvent := historyEvent{ID: "00000000-0000-4000-8000-000000000002", Date: time.Now().UTC(), Title: "Fixture", Level: "info", Count: 1, Detail: "Fixture metadata", Source: "Demo logs", Kind: "match"}
	validInput, _ := json.Marshal(validEvent)
	if err := alertHistoryCLI([]string{"add"}, bytes.NewReader(validInput), &out); err == nil {
		t.Fatal("append overwrote corrupted history")
	}
	before, _ := os.ReadFile(path)
	if err := alertHistoryCLI([]string{"add"}, strings.NewReader(`{"command":"anything"}`), &out); err == nil {
		t.Fatal("accepted arbitrary metadata")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("corrupt history overwritten")
	}
	if err := alertHistoryCLI([]string{"clear"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".original", path); err != nil {
		t.Fatal(err)
	}
	if err := alertHistoryCLI([]string{"clear"}, strings.NewReader(""), &out); err == nil {
		t.Fatal("followed history symlink")
	}
}
