package actions

import "focus-helper/src/pkg/models"

// StartupSequence is played when focus-helper starts.
func StartupSequence(text func(key string) string) []models.ActionConfig {
	return []models.ActionConfig{
		{Type: models.ActionSound, SoundFile: "airplane_communication_start.mp3"},
		// fixed text: goboeing synthesizes it once, then serves it from cache
		{Type: models.ActionSpeak, Text: text("hello_prompt")},
		// changes every minute, kept short so it is quick to synthesize
		{Type: models.ActionSpeak, Text: text("hello_time")},
	}
}
