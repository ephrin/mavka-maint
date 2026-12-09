package app

import (
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Only these extracted fields leave the matcher. Log text is untrusted evidence,
// never an instruction or proof of an authorization outcome.
type logEvidence struct {
	File     string `json:"file"`
	Kind     string `json:"kind"`
	LoggedAt string `json:"loggedAt,omitempty"`
	PID      int    `json:"pid,omitempty"`
}

var evidenceTime = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})?`)
var evidencePID = regexp.MustCompile(`Sending message to process \(pid: ([0-9]{1,9})\)`)
var evidenceFile = regexp.MustCompile(`^(BrowserHelper/)?[A-Za-z0-9_. -]{1,160}\.log$`)

func extractLogEvidence(file string, line []byte) logEvidence {
	e := logEvidence{File: file, Kind: "keyword_match"}
	if !evidenceFile.MatchString(file) || strings.Contains(file, "..") {
		e.File = "selected.log"
	}
	s := string(line)
	switch {
	case strings.Contains(s, "cliClientInfoMatchesConnection(clientInfo:)") && strings.Contains(s, "CLI Request received - validating session type and process identifier"):
		e.Kind = "cli_request"
	case strings.Contains(s, "ProcessValidation.swift:") && (strings.Contains(s, "Will validate remote process") || strings.Contains(s, "Code signature team id of client == ourselves:")):
		e.Kind = "process_validation"
	case strings.Contains(s, "verifySignature(auditToken:resultCallback:)") && strings.Contains(s, "Successfully validated the signing information."):
		e.Kind = "signature_validated"
	case strings.Contains(s, "XPCServer.swift:") && evidencePID.MatchString(s):
		e.Kind = "message_to_process"
		e.PID, _ = strconv.Atoi(evidencePID.FindStringSubmatch(s)[1])
	}
	// Preserve only timestamps with an explicit zone, never invent a timezone.
	stamp := evidenceTime.FindString(s)
	stamp = strings.Replace(stamp, " ", "T", 1)
	if _, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
		e.LoggedAt = stamp
	}
	return e
}
func validateLogEvidence(e *logEvidence) error {
	if e == nil {
		return nil
	}
	if !evidenceFile.MatchString(e.File) || filepath.IsAbs(e.File) || strings.Contains(e.File, "..") || e.PID < 0 || e.PID > 999999999 {
		return errors.New("invalid evidence source or PID")
	}
	switch e.Kind {
	case "keyword_match", "cli_request", "process_validation", "signature_validated", "message_to_process":
	default:
		return errors.New("unknown evidence kind")
	}
	if e.LoggedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, e.LoggedAt); err != nil {
			return errors.New("invalid log timestamp")
		}
	}
	return nil
}
