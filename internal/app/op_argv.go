package app

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"unicode/utf8"
)

const processArgvLimit = 64 * 1024
const processArgCountLimit = 256

// Decode only argc NUL-terminated arguments. Never split the whole block: its
// trailing bytes may be environment variables, not command arguments.
func decodeProcessArgv(data []byte) ([]string, error) {
	invalid := errors.New("invalid process argument block")
	if len(data) < 5 || len(data) > processArgvLimit {
		return nil, invalid
	}
	argc := int(binary.LittleEndian.Uint32(data[:4])) // supported macOS CPUs are little endian
	if argc < 1 || argc > processArgCountLimit {
		return nil, invalid
	}
	rest := data[4:]
	end := bytes.IndexByte(rest, 0)
	if end < 1 {
		return nil, invalid
	}
	rest = rest[end+1:]
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	} // exec-path alignment padding
	args := make([]string, 0, argc)
	for i := 0; i < argc; i++ {
		end = bytes.IndexByte(rest, 0)
		if end < 0 || end > 8192 || !utf8.Valid(rest[:end]) {
			return nil, invalid
		}
		args = append(args, string(rest[:end]))
		rest = rest[end+1:]
	}
	if filepath.Base(args[0]) != "op" {
		return nil, invalid
	}
	return args, nil
}
