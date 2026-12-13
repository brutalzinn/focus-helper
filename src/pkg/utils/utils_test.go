package utils

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		name     string
		duration time.Duration
		hUnit    string
		mUnit    string
		sUnit    string
		expected string
	}{
		{
			name:     "hours, minutes, seconds",
			duration: 2*time.Hour + 30*time.Minute + 45*time.Second,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "2h 30m 45s",
		},
		{
			name:     "minutes and seconds only",
			duration: 30*time.Minute + 45*time.Second,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "30m 45s",
		},
		{
			name:     "seconds only",
			duration: 45 * time.Second,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "45s",
		},
		{
			name:     "zero duration",
			duration: 0,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "0s",
		},
		{
			name:     "custom units",
			duration: 1*time.Hour + 15*time.Minute + 30*time.Second,
			hUnit:    " hours",
			mUnit:    " minutes",
			sUnit:    " seconds",
			expected: "1 hours 15 minutes 30 seconds",
		},
		{
			name:     "exact hour",
			duration: 2 * time.Hour,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "2h 0m 0s",
		},
		{
			name:     "exact minute",
			duration: 5 * time.Minute,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "5m 0s",
		},
		{
			name:     "large duration",
			duration: 25*time.Hour + 30*time.Minute + 15*time.Second,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "25h 30m 15s",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FormatDuration(tt.duration, tt.hUnit, tt.mUnit, tt.sUnit)
			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}

func TestClearTempAudioOnExit(t *testing.T) {
	tempDir := t.TempDir()

	originalConfigPath := os.Getenv("FOCUSHELPER_CONFIG_PATH")
	defer func() {
		if originalConfigPath != "" {
			os.Setenv("FOCUSHELPER_CONFIG_PATH", originalConfigPath)
		} else {
			os.Unsetenv("FOCUSHELPER_CONFIG_PATH")
		}
	}()

	os.Setenv("FOCUSHELPER_CONFIG_PATH", tempDir)

	tempAudioDir := filepath.Join(tempDir, "temp_audio")
	err := os.MkdirAll(tempAudioDir, 0755)
	if err != nil {
		t.Fatalf("Failed to create temp audio dir: %v", err)
	}

	testFile := filepath.Join(tempAudioDir, "test.wav")
	err = os.WriteFile(testFile, []byte("test data"), 0644)
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	if _, err := os.Stat(testFile); os.IsNotExist(err) {
		t.Fatal("Test file should exist before clearing")
	}

	ClearTempAudioOnExit()

	if _, err := os.Stat(tempAudioDir); !os.IsNotExist(err) {
		t.Error("Temp audio directory should be removed after clearing")
	}
}

func TestClearTempAudioOnExit_NonExistentDir(t *testing.T) {
	tempDir := t.TempDir()

	originalConfigPath := os.Getenv("FOCUSHELPER_CONFIG_PATH")
	defer func() {
		if originalConfigPath != "" {
			os.Setenv("FOCUSHELPER_CONFIG_PATH", originalConfigPath)
		} else {
			os.Unsetenv("FOCUSHELPER_CONFIG_PATH")
		}
	}()

	os.Setenv("FOCUSHELPER_CONFIG_PATH", tempDir)

	ClearTempAudioOnExit()

	tempAudioDir := filepath.Join(tempDir, "temp_audio")
	if _, err := os.Stat(tempAudioDir); !os.IsNotExist(err) {
		t.Error("Non-existent directory should not cause errors")
	}
}

func TestFormatDuration_EdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		duration time.Duration
		hUnit    string
		mUnit    string
		sUnit    string
		expected string
	}{
		{
			name:     "microseconds",
			duration: 500 * time.Microsecond,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "0s",
		},
		{
			name:     "milliseconds",
			duration: 500 * time.Millisecond,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "0s",
		},
		{
			name:     "nanoseconds",
			duration: 500 * time.Nanosecond,
			hUnit:    "h",
			mUnit:    "m",
			sUnit:    "s",
			expected: "0s",
		},
		{
			name:     "empty units",
			duration: 2*time.Hour + 30*time.Minute + 45*time.Second,
			hUnit:    "",
			mUnit:    "",
			sUnit:    "",
			expected: "2 30 45",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FormatDuration(tt.duration, tt.hUnit, tt.mUnit, tt.sUnit)
			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}
