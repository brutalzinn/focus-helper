package persona

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"focus-helper/src/pkg/audio"
	"focus-helper/src/pkg/config"
	"focus-helper/src/pkg/language"
	"focus-helper/src/pkg/tts"
	"focus-helper/src/pkg/variables"
)

type ATCPersona struct {
	proc *variables.Processor
}

func NewATCPersona(vp *variables.Processor) *ATCPersona {
	return &ATCPersona{proc: vp}
}

func (a *ATCPersona) GetName() string {
	return "atc_tower"
}

func (a *ATCPersona) GetText(lm *language.LanguageManager, context string) (string, error) {
	return a.proc.Process(context, a.GetName()), nil
}

// ProcessAudio asks goboeing for the cockpit voice and plays it.
func (a *ATCPersona) ProcessAudio(text string) error {
	dir := filepath.Join(config.GetUserConfigPath(), config.TEMP_AUDIO_DIR)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("%d_%s.wav", time.Now().UnixNano(), a.GetName()))
	defer os.Remove(path)
	if err := tts.SynthesizeToFile(text, path); err != nil {
		return err
	}
	return audio.PlaySound(path, 1.0)
}
