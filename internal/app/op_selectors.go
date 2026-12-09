package app

import (
	"encoding/csv"
	"net/url"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type opTarget struct {
	Vault  string   `json:"vault"`
	Item   string   `json:"item"`
	Fields []string `json:"fields"`
}

// This parser accepts exact argv, never shell text. Only the complete grammar
// of supported read commands can release selectors. Unknown flags, malformed
// options and assignments fail closed; their values never enter the result.
func summarizeOP(argv []string) opPreview {
	hidden := opPreview{Summary: "op (arguments hidden)", Detail: "Selectors unavailable for this command. Secret-bearing arguments, input and output are hidden."}
	if len(argv) == 0 || len(argv) > processArgCountLimit || filepath.Base(argv[0]) != "op" {
		return hidden
	}
	if len(argv) == 2 && argv[1] == "daemon" {
		return opPreview{}
	}
	positional := []string{}
	values := map[string][]string{}
	bools := map[string]bool{}
	flags := map[string]bool{}
	ended := false
	for i := 1; i < len(argv); i++ {
		arg := argv[i]
		if ended || !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		if arg == "--" {
			ended = true
			continue
		}
		name, value, inline := strings.Cut(arg, "=")
		switch name {
		case "-o":
			name = "--out-file"
		case "-f":
			name = "--force"
		case "-n":
			name = "--no-newline"
		case "-h":
			name = "--help"
		case "-v":
			name = "--version"
		}
		flags[name] = true
		switch name {
		case "--vault", "--fields", "--format", "--account", "--session", "--config", "--encoding", "--tags", "--categories", "--out-file", "--file-mode":
			if !inline {
				i++
				if i >= len(argv) {
					return hidden
				}
				value = argv[i]
			}
			// Only strings with a known selector role are retained for display parsing.
			if name == "--vault" || name == "--fields" || name == "--format" {
				values[name] = append(values[name], value)
			}
		case "--otp", "--share-link", "--reveal", "--include-archive", "--favorite", "--long", "--force", "--no-newline", "--cache", "--debug", "--iso-timestamps", "--no-color", "--help", "--version":
			if _, seen := bools[name]; seen {
				return hidden
			}
			if inline && value != "true" && value != "false" {
				return hidden
			}
			bools[name] = !inline || value == "true"
		default:
			return hidden
		}
	}
	if len(positional) == 0 {
		return hidden
	}
	command := positional[0]
	operands := positional[1:]
	if command == "item" || command == "document" || command == "vault" || command == "account" {
		if len(operands) == 0 {
			return hidden
		}
		command += " " + operands[0]
		operands = operands[1:]
	}
	if command == "item ls" {
		command = "item list"
	}
	switch command {
	case "item get", "item list", "read", "document get":
	case "item create", "item edit", "item delete", "item archive", "document create", "document edit", "vault list", "account list", "run", "inject", "signin", "signout", "export":
		hidden.Summary = "op " + command + " [arguments hidden]"
		return hidden
	default:
		return hidden
	}
	hidden.Summary = "op " + command + " [selectors unavailable]"
	// Command-specific allowlists prevent a known flag from being interpreted in
	// the wrong command's grammar. No reading templates, stdin, files or env.
	for name := range flags {
		switch name {
		case "--account", "--session", "--config", "--encoding", "--format", "--cache", "--debug", "--iso-timestamps", "--no-color", "--help", "--version":
		case "--vault", "--include-archive":
			if command == "read" {
				return hidden
			}
		case "--fields", "--otp", "--share-link", "--reveal":
			if command != "item get" {
				return hidden
			}
		case "--tags", "--categories", "--favorite", "--long":
			if command != "item list" {
				return hidden
			}
		case "--out-file", "--file-mode", "--force":
			if command != "read" && command != "document get" {
				return hidden
			}
		case "--no-newline":
			if command != "read" {
				return hidden
			}
		}
	}
	if bools["--help"] || bools["--version"] {
		hidden.Detail = "Help/version invocation; no access request is established."
		return hidden
	}
	if len(values["--vault"]) > 1 || len(values["--format"]) > 1 {
		return hidden
	}
	target := opTarget{Vault: "Not specified in arguments", Item: "Not specified in arguments", Fields: []string{}}
	if len(values["--vault"]) == 1 {
		v, ok := safeOPSelector(values["--vault"][0])
		if !ok {
			return hidden
		}
		target.Vault = v
	}
	summary := "op " + command
	if len(values["--format"]) == 1 {
		switch values["--format"][0] {
		case "json", "human-readable":
			summary += " --format=" + values["--format"][0]
		default:
			return hidden
		}
	}
	detail := "Selectors as supplied; names/IDs are not resolved. Field selection describes requested output, not a limit on the account/session grant or internal data access. Values are never displayed."
	switch command {
	case "item list":
		if len(operands) != 0 {
			return hidden
		}
		target.Item = "Items matching the command’s filters"
		target.Fields = []string{"Item metadata (no field selector)"}
	case "item get", "document get":
		if len(operands) > 1 {
			return hidden
		}
		if len(operands) == 0 || operands[0] == "-" {
			if command == "document get" {
				return hidden
			}
			target.Item = "From stdin (not inspected)"
		} else if strings.HasPrefix(operands[0], "https://") || strings.HasPrefix(operands[0], "http://") {
			target.Item = "Sharing link hidden"
		} else {
			item, ok := safeOPSelector(operands[0])
			if !ok {
				return hidden
			}
			target.Item = item
		}
		if command == "document get" {
			target.Fields = []string{"Document contents"}
			break
		}
		modes := 0
		if len(values["--fields"]) > 0 {
			modes++
		}
		if bools["--otp"] {
			modes++
		}
		if bools["--share-link"] {
			modes++
		}
		if modes > 1 {
			return hidden
		}
		for _, raw := range values["--fields"] {
			fields, ok := safeOPFields(raw)
			if !ok {
				return hidden
			}
			target.Fields = append(target.Fields, fields...)
			if len(target.Fields) > 16 {
				return hidden
			}
		}
		if bools["--otp"] {
			target.Fields = []string{"Primary one-time password (--otp)"}
		}
		if bools["--share-link"] {
			target.Fields = []string{"Item sharing link (--share-link)"}
		}
		if len(target.Fields) == 0 {
			target.Fields = []string{"Whole item (no --fields selector)"}
		}
		if bools["--reveal"] {
			detail += " The command requests --reveal; returned values remain hidden here."
		}
	case "read":
		if len(operands) != 1 {
			return hidden
		}
		t, ok := safeOPReference(operands[0])
		if !ok {
			return hidden
		}
		target = t
	}
	size := len(target.Vault) + len(target.Item)
	for _, field := range target.Fields {
		size += len(field)
	}
	if size > 1024 {
		return hidden
	}
	return opPreview{Summary: summary, Detail: detail, Target: &target}
}

func safeOPSelector(s string) (string, bool) {
	// Assignment syntax and URLs can carry values/tokens rather than names.
	// Reject those instead of attempting heuristic secret redaction.
	if strings.TrimSpace(s) == "" || len(s) > 256 || !utf8.ValidString(s) || strings.ContainsAny(s, "=\x00") || strings.Contains(s, "://") || strings.HasPrefix(s, "-") {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	return s, true
}
func safeOPFields(raw string) ([]string, bool) {
	if len(raw) > 4096 {
		return nil, false
	}
	r := csv.NewReader(strings.NewReader(raw))
	r.FieldsPerRecord = -1
	list, err := r.Read()
	if err != nil || len(list) == 0 || len(list) > 16 {
		return nil, false
	}
	// csv.Reader accepts a newline record; selectors must be one record and must
	// not let unparsed trailing records escape the complete-grammar check.
	if strings.ContainsAny(raw, "\r\n") {
		return nil, false
	}
	result := []string{}
	for _, s := range list {
		prefix := ""
		if key, value, has := strings.Cut(s, "="); has {
			if key != "label" && key != "type" {
				return nil, false
			}
			prefix = key + "="
			s = value
		}
		value, ok := safeOPSelector(s)
		if !ok {
			return nil, false
		}
		result = append(result, prefix+value)
	}
	return result, true
}
func safeOPReference(reference string) (opTarget, bool) {
	t := opTarget{}
	if !strings.HasPrefix(reference, "op://") || len(reference) > 2048 {
		return t, false
	}
	path, _, query := strings.Cut(strings.TrimPrefix(reference, "op://"), "?")
	if strings.Contains(path, "#") {
		return t, false
	}
	parts := strings.Split(path, "/")
	if len(parts) != 3 && len(parts) != 4 {
		return t, false
	}
	for i, p := range parts {
		value, err := url.PathUnescape(p)
		if err != nil {
			return t, false
		}
		s, ok := safeOPSelector(value)
		if !ok {
			return t, false
		}
		parts[i] = s
	}
	t.Vault = parts[0]
	t.Item = parts[1]
	t.Fields = []string{strings.Join(parts[2:], " / ")}
	if query {
		t.Fields[0] += " (reference modifiers hidden)"
	}
	return t, true
}
