package utils

import (
	"fmt"
	"focus-helper/src/pkg/config"
	"log"
	"os"
	"path/filepath"
)

func ClearTempAudioOnExit() {
	tempAudioDir := filepath.Join(config.GetUserConfigPath(), config.TEMP_AUDIO_DIR)
	if _, err := os.Stat(tempAudioDir); os.IsNotExist(err) {
		return
	}

	err := os.RemoveAll(tempAudioDir)
	if err != nil {
		log.Printf("Error clearing temp_audio: %v", err)
	} else {
		fmt.Println("All files inside temp_audio have been cleared.")
	}
}
