package loggin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsImportantLogFiltersHeartbeatFromStdout(t *testing.T) {
	if IsImportantLog("2026/12/16 01:14:42 Checking hyperfocus...") {
		t.Fatal("routine heartbeat should stay out of stdout")
	}
	if !IsImportantLog("2026/12/16 01:14:42 Error closing session: boom") {
		t.Fatal("error should reach stdout")
	}
	if !IsImportantLog("2026/12/16 01:14:42 --- Starting focus helper ---") {
		t.Fatal("startup should reach stdout")
	}
	if !IsImportantLog("2026/12/16 01:14:42 Interrupt signal received, initiating shutdown...") {
		t.Fatal("shutdown should reach stdout")
	}
}

func TestSplitWriterRoutesImportantOnlyToStdout(t *testing.T) {
	var file, out bytes.Buffer
	w := &splitWriter{file: &file, stdout: &out}
	_, _ = w.Write([]byte("Checking hyperfocus...\n"))
	_, _ = w.Write([]byte("MCP server error: boom\n"))
	if !strings.Contains(file.String(), "Checking hyperfocus") || !strings.Contains(file.String(), "MCP server error") {
		t.Fatalf("file missing lines: %q", file.String())
	}
	if strings.Contains(out.String(), "Checking hyperfocus") {
		t.Fatalf("heartbeat leaked to stdout: %q", out.String())
	}
	if !strings.Contains(out.String(), "MCP server error") {
		t.Fatalf("error missing from stdout: %q", out.String())
	}
}

func TestWriteHookEventStructuredJSONL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("FOCUSHELPER_HOOK_LOG", path)
	WriteHookEvent(HookEvent{Tier: "time_critical", Decision: "executes", Reason: "Magi called trigger_alert", Source: "magi"})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := string(data)
	for _, want := range []string{`"timestamp"`, `"tier":"time_critical"`, `"decision":"executes"`, `"reason":"Magi called trigger_alert"`} {
		if !strings.Contains(line, want) {
			t.Errorf("hook log missing %s: %s", want, line)
		}
	}
}
