package actions

import "focus-helper/src/pkg/models"

// HyperfocusWarningSequence is played when the user crosses the hyperfocus
// threshold: only voice speak audio, with the warning and current time as
// separate spoken phrases.
func HyperfocusWarningSequence(text func(key string) string) []models.ActionConfig {
	return []models.ActionConfig{
		// fixed text: goboeing synthesizes it once, then serves it from cache
		{Type: models.ActionSpeak, Text: text("hyperfocus_warning")},
		// changes every minute, kept short so it is quick to synthesize
		{Type: models.ActionSpeak, Text: text("hyperfocus_time")},
	}
}
