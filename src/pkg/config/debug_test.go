package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// -debug loads profiles.debug.json from the config dir, thresholds as written.
func TestLoadConfigDebugUsesDebugFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FOCUSHELPER_CONFIG_PATH", dir)
	debugJSON := `[{"name":"default","alert_levels":[{"enabled":true,"level":"advisory","threshold":"7s","actions":[]}]}]`
	if err := os.WriteFile(filepath.Join(dir, DEBUG_PROFILES_FILE_NAME), []byte(debugJSON), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig("default", true)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DEBUG {
		t.Error("DEBUG not set")
	}
	if got := cfg.AlertLevels[0].Threshold.Duration; got != 7*time.Second {
		t.Errorf("threshold = %s, want 7s", got)
	}
}
