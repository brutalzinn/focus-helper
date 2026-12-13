package utils

import (
	"os"
	"path/filepath"
	"testing"
)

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
