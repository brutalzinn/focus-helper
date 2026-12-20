package loggin

import (
	"focus-helper/src/pkg/models"
	"io"
	"log"
	"os"
	"strings"
)

type splitWriter struct {
	file   io.Writer
	stdout io.Writer
}

func (w *splitWriter) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	if err != nil {
		return n, err
	}
	if IsImportantLog(string(p)) {
		_, _ = w.stdout.Write(p)
	}
	return len(p), nil
}

// IsImportantLog keeps stdout.log for startup/shutdown, configuration and
// error-level lines while routine polling stays only in focushelper.log.
func IsImportantLog(line string) bool {
	l := strings.ToLower(line)
	for _, marker := range []string{
		"--- starting focus helper ---",
		"running in debug mode",
		"debug mode: using",
		"session timeout",
		"starting fresh",
		"resumed existing session",
		"restored focus time from opentogg",
		"interrupt signal received",
		"closing current session",
		"all services stopped",
		"shutdown timeout",
		"stopping activity monitor",
		"mcp server initialized",
		"mcp server started",
		"mcp server starting",
		"activity monitor started",
		"event loop started",
		"shutdown signal received",
		"plugin ",
		"error",
		"failed",
		"failure",
		"panic",
		"unavailable",
		"unreachable",
		"cannot ",
		"could not",
		"restarting in",
	} {
		if strings.Contains(l, marker) {
			return true
		}
	}
	return false
}

func SetupLogger(appConfig *models.Config) {
	if appConfig.LogFile == "" {
		appConfig.LogFile = "focus_helper.log"
	}

	// Truncate on every start so each run begins with a clean log file.
	f, err := os.OpenFile(appConfig.LogFile, os.O_TRUNC|os.O_CREATE|os.O_WRONLY, 0666)
	if err != nil {
		log.Fatalf("Error opening log file: %v", err)
	}
	log.SetOutput(&splitWriter{file: f, stdout: os.Stdout})
}
