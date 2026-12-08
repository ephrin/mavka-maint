package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAdministrativeArgumentsRejectCommandsAndSystemDomains(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS administrative commands")
	}
	i, _ := newInspector("")
	for _, tc := range [][2]string{{"service", "system/com.example.app"}, {"service", "x; touch unwanted"}, {"process", "1 -o command"}, {"process", "-1"}, {"ports", "65536"}, {"ports", "80;kill"}, {"ports", "0"}} {
		if _, err := i.adminInspect(context.Background(), tc[0], tc[1]); err == nil {
			t.Errorf("unsafe administrative argument accepted: %q", tc)
		}
	}
}

func TestFormatDiagnosticsDiscloseStatusWithoutValues(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.json"), []byte("{\"value\":\"PRIVATE_VALUE_5830\"}\r\n"), 0600)
	i, err := newInspector(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer i.close()
	for _, kind := range []string{"stat", "json-check", "text-check"} {
		s, err := i.adminInspect(context.Background(), kind, "app.json")
		if err != nil || strings.Contains(s, "PRIVATE_VALUE_5830") {
			t.Fatalf("metadata diagnostic %s disclosed content or failed: %s %v", kind, s, err)
		}
	}
	os.WriteFile(filepath.Join(dir, "app.json"), []byte("{} {}"), 0600)
	if s, err := i.adminInspect(context.Background(), "json-check", "app.json"); err != nil || !strings.Contains(s, "Invalid JSON") {
		t.Fatal("accepted multiple JSON documents", s, err)
	}
}
