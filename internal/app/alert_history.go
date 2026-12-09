package app

import (
	"bytes"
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
)

const alertHistoryLimit = 1024 * 1024
const alertHistoryCount = 500

var historyEventID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type historyEvent struct {
	Evidence     *logEvidence `json:"evidence,omitempty"`
	Notification string       `json:"notification,omitempty"`
	ID           string       `json:"id"`
	Date         time.Time    `json:"date"`
	Title        string       `json:"title"`
	Level        string       `json:"level"`
	Count        int          `json:"count"`
	Detail       string       `json:"detail"`
	Source       string       `json:"source"`
	Kind         string       `json:"kind"`
}
type historyDocument struct {
	Version int            `json:"version"`
	Events  []historyEvent `json:"events"`
}

func validateHistoryEvent(event historyEvent) error {
	if err := validateLogEvidence(event.Evidence); err != nil {
		return err
	}
	if !validNotification(event.Notification) {
		return errors.New("invalid notification status")
	}
	if !historyEventID.MatchString(event.ID) || event.Date.IsZero() || event.Count < 0 || event.Count > 1000000000 {
		return errors.New("invalid event identifier, date or count")
	}
	for _, field := range []struct {
		value string
		limit int
	}{{event.Title, 160}, {event.Detail, 400}, {event.Source, 80}} {
		if strings.TrimSpace(field.value) == "" || len(field.value) > field.limit || strings.IndexFunc(field.value, unicode.IsControl) >= 0 {
			return errors.New("event text is blank, oversized or contains control characters")
		}
	}
	if event.Level != "info" && event.Level != "warning" && event.Level != "critical" {
		return errors.New("invalid event level")
	}
	if event.Kind != "match" && event.Kind != "notice" && event.Kind != "status" {
		return errors.New("invalid event kind")
	}
	return nil
}
func decodeHistory(data []byte) (historyDocument, error) {
	doc := historyDocument{Version: 1, Events: []historyEvent{}}
	if len(data) == 0 {
		return doc, errors.New("empty event history")
	}
	if len(data) > alertHistoryLimit {
		return doc, errors.New("event history exceeds 1 MiB")
	}
	if err := strictAlertJSON(data, &doc); err != nil {
		return doc, err
	}
	if doc.Version != 1 || doc.Events == nil || len(doc.Events) > alertHistoryCount {
		return doc, errors.New("invalid history version or event count")
	}
	ids := map[string]bool{}
	for _, event := range doc.Events {
		if err := validateHistoryEvent(event); err != nil {
			return doc, err
		}
		if ids[event.ID] {
			return doc, errors.New("duplicate event identifier")
		}
		ids[event.ID] = true
	}
	sort.SliceStable(doc.Events, func(i, j int) bool { return doc.Events[i].Date.After(doc.Events[j].Date) })
	return doc, nil
}

// A fixed metadata-only archive, separate from configuration and raw logs.
// Commands are intentionally absent from the model's MCP registry.
func alertHistoryCLI(args []string, input io.Reader, output io.Writer) error {
	if len(args) != 1 || (args[0] != "read" && args[0] != "add" && args[0] != "clear" && args[0] != "notification") {
		return errors.New("usage: mavka-maint alert-history read|add|clear|notification")
	}
	var receipt struct {
		ID           string `json:"id"`
		Notification string `json:"notification"`
	}
	if args[0] == "notification" {
		data, err := io.ReadAll(io.LimitReader(input, 1025))
		if err != nil {
			return err
		}
		if len(data) > 1024 || strictAlertJSON(data, &receipt) != nil || !historyEventID.MatchString(receipt.ID) || receipt.Notification == "" || !validNotification(receipt.Notification) {
			return errors.New("invalid notification receipt")
		}
	}
	var event historyEvent
	if args[0] == "add" {
		data, err := io.ReadAll(io.LimitReader(input, 4097))
		if err != nil {
			return err
		}
		if len(data) > 4096 {
			return errors.New("event metadata exceeds 4 KiB")
		}
		if err = strictAlertJSON(data, &event); err != nil {
			return err
		}
		if err = validateHistoryEvent(event); err != nil {
			return err
		}
	}
	directory, err := alertRulesDirectory()
	if err != nil {
		return err
	}
	root, err := openLogDirectory(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Getuid()) || info.Mode().Perm()&0077 != 0 {
		return errors.New("history directory must be yours with mode 700")
	}
	lock, err := acquire(filepath.Join(directory, "events.lock"))
	if err != nil {
		return err
	}
	defer release(lock)
	path := filepath.Join(directory, "events.json")
	before, err := readPrivateAlertFile(path, true, alertHistoryLimit)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	doc := historyDocument{Version: 1, Events: []historyEvent{}}
	if args[0] != "clear" && !missing {
		doc, err = decodeHistory(before)
		if err != nil {
			return fmt.Errorf("saved event history is invalid; it was not overwritten: %w", err)
		}
	}
	switch args[0] {
	case "notification":
		for i := range doc.Events {
			if doc.Events[i].ID == receipt.ID {
				doc.Events[i].Notification = receipt.Notification
				break
			}
		}
	case "add":
		duplicate := false
		for _, old := range doc.Events {
			if old.ID == event.ID {
				duplicate = true
				break
			}
		}
		if !duplicate {
			doc.Events = append([]historyEvent{event}, doc.Events...)
		}
		sort.SliceStable(doc.Events, func(i, j int) bool { return doc.Events[i].Date.After(doc.Events[j].Date) })
		if len(doc.Events) > alertHistoryCount {
			doc.Events = doc.Events[:alertHistoryCount]
		}
	case "read":
		return json.NewEncoder(output).Encode(doc)
	}
	encoded, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if len(encoded) > alertHistoryLimit {
		return errors.New("event history exceeds 1 MiB")
	}
	temporary, err := os.CreateTemp(directory, ".events-")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err = temporary.Write(encoded); err == nil {
		err = temporary.Sync()
	}
	closeErr := temporary.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	current, currentErr := readPrivateAlertFile(path, true, alertHistoryLimit)
	if missing {
		if !errors.Is(currentErr, os.ErrNotExist) {
			return errors.New("event history appeared during save")
		}
	} else if currentErr != nil || !bytes.Equal(current, before) {
		return errors.New("event history changed during save")
	}
	if err = os.Rename(temporary.Name(), path); err != nil {
		return err
	}
	if err = syncDirectory(directory); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(doc)
}

func validNotification(status string) bool {
	switch status {
	case "", "pending", "disabled", "below_threshold", "not_authorized", "submitted", "in_center", "not_found", "failed", "demo":
		return true
	}
	return false
}
