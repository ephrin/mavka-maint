package app

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestOPSelectorsReadCommands(t *testing.T) {
	cases := []struct {
		name        string
		argv        []string
		vault, item string
		fields      []string
	}{
		{"quoted names", []string{"op", "item", "get", "Production Login", "--vault", "Team Vault", "--fields", "label=username,label=password", "--format=json"}, "Team Vault", "Production Login", []string{"label=username", "label=password"}},
		{"global flags", []string{"op", "--session", "DO_NOT_DISPLAY", "--account=DO_NOT_DISPLAY", "item", "get", "Ключ доступу", "--vault=Особисте", "--fields=label=API Key"}, "Особисте", "Ключ доступу", []string{"label=API Key"}},
		{"reference", []string{"op", "read", "op://Team Vault/Production Login/Database/password?attribute=otp&private=DO_NOT_DISPLAY"}, "Team Vault", "Production Login", []string{"Database / password (reference modifiers hidden)"}},
		{"escaped reference", []string{"op", "read", "op://Team%20Vault/Build%20Key/password"}, "Team Vault", "Build Key", []string{"password"}},
		{"default scope", []string{"op", "item", "get", "abcdef123"}, "Not specified in arguments", "abcdef123", []string{"Whole item (no --fields selector)"}},
		{"stdin", []string{"op", "item", "get", "-", "--fields", "type=concealed"}, "Not specified in arguments", "From stdin (not inspected)", []string{"type=concealed"}},
		{"list", []string{"op", "item", "ls", "--vault", "Team", "--tags", "DO_NOT_DISPLAY"}, "Team", "Items matching the command’s filters", []string{"Item metadata (no field selector)"}},
		{"document", []string{"op", "document", "get", "Design Document", "--vault=Team", "-o", "DO_NOT_DISPLAY"}, "Team", "Design Document", []string{"Document contents"}},
		{"otp", []string{"op", "item", "get", "Login", "--otp"}, "Not specified in arguments", "Login", []string{"Primary one-time password (--otp)"}},
		{"csv", []string{"op", "item", "get", "Login", "--fields", `"label=Name, With Comma",type=concealed`, "--fields=label=API Key"}, "Not specified in arguments", "Login", []string{"label=Name, With Comma", "type=concealed", "label=API Key"}},
		{"option terminator", []string{"op", "item", "get", "--vault=Team", "--", "Name with spaces"}, "Team", "Name with spaces", []string{"Whole item (no --fields selector)"}},
		{"sharing token hidden", []string{"op", "item", "get", "https://example.invalid/DO_NOT_DISPLAY", "--vault=Team"}, "Team", "Sharing link hidden", []string{"Whole item (no --fields selector)"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := summarizeOP(c.argv)
			if p.Target == nil || p.Target.Vault != c.vault || p.Target.Item != c.item || !reflect.DeepEqual(p.Target.Fields, c.fields) {
				t.Fatalf("wrong target: %+v", p.Target)
			}
			data, _ := json.Marshal(p)
			if bytes.Contains(data, []byte("DO_NOT_DISPLAY")) {
				t.Fatal("secret-bearing argument leaked")
			}
		})
	}
}
func TestOPSelectorsFailClosed(t *testing.T) {
	for _, args := range [][]string{
		{"item", "get", "Login", "--unknown", "DO_NOT_DISPLAY"},
		{"item", "get", "Login", "--fields", "password=DO_NOT_DISPLAY"},
		{"item", "get", "Login", "--fields", "label=password=DO_NOT_DISPLAY"},
		{"item", "get", "Login", "--vault"},
		{"item", "get", "Login", "--vault=A", "--vault=DO_NOT_DISPLAY"},
		{"item", "get", "Login", "--fields=password", "--otp"},
		{"item", "get", "Login", "--fields", "label=a\nDO_NOT_DISPLAY"},
		{"item", "get", "Login", "--reveal=DO_NOT_DISPLAY"},
		{"item", "get", "password=DO_NOT_DISPLAY"},
		{"item", "get", "\u202eDO_NOT_DISPLAY"},
		{"item", "get", "DO_NOT_DISPLAY", "second positional"},
		{"item", "get", "Login", "--fields", strings.Repeat("label="+strings.Repeat("x", 120)+",", 15) + "password"},
		{"item", "list", "--fields=DO_NOT_DISPLAY"},
		{"read", "op://Team/Item/password=DO_NOT_DISPLAY"},
		{"read", "op://Team/Item/password%3DDO_NOT_DISPLAY"},
		{"read", "op://Team/Item/field", "--vault=DO_NOT_DISPLAY"},
		{"read", "op://Team/Item"},
		{"read", "op://Team/Item/field/extra/path"},
		{"read", "op://Team/Item/field#DO_NOT_DISPLAY"},
		{"run", "--", "printenv", "DO_NOT_DISPLAY"},
		{"inject", "--in-file=DO_NOT_DISPLAY"},
		{"item", "edit", "Login", "--vault=Team", "password=DO_NOT_DISPLAY"},
		{"item", "create", "--vault=Team", "password=DO_NOT_DISPLAY"},
		{"item", "get", "Login", "--template=DO_NOT_DISPLAY"},
	} {
		p := summarizeOP(append([]string{"op"}, args...))
		if p.Target != nil {
			t.Fatal("ambiguous command released selectors")
		}
		data, _ := json.Marshal(p)
		if bytes.Contains(data, []byte("DO_NOT_DISPLAY")) {
			t.Fatal("secret value leaked")
		}
	}
	if summarizeOP([]string{"op", "daemon"}).Summary != "" {
		t.Fatal("cache daemon treated as request")
	}
}
func TestProcessArgvDecoderStopsBeforeEnvironment(t *testing.T) {
	argv := []string{"op", "item", "get", "Name with spaces", "", "--fields=label=API Key"}
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, uint32(len(argv)))
	data = append(data, []byte("/fixture/op\x00\x00\x00")...)
	for _, arg := range argv {
		data = append(data, []byte(arg)...)
		data = append(data, 0)
	}
	end := len(data)
	data = append(data, []byte("OP_SESSION=DO_NOT_DECODE\x00OP_VAULT=DO_NOT_RESOLVE\x00")...)
	decoded, err := decodeProcessArgv(data)
	if err != nil || !reflect.DeepEqual(decoded, argv) {
		t.Fatal("argv boundary decoding failed", err)
	}
	for _, bad := range [][]byte{nil, data[:3], data[:end-1], bytes.Repeat([]byte{0}, 9)} {
		if _, err := decodeProcessArgv(bad); err == nil {
			t.Fatal("accepted truncated/invalid arguments")
		}
	}
	huge := bytes.Clone(data)
	binary.LittleEndian.PutUint32(huge, processArgCountLimit+1)
	if _, err := decodeProcessArgv(huge); err == nil {
		t.Fatal("accepted oversized argc")
	}
}
