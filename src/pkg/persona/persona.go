package persona

import (
	"fmt"

	"focus-helper/src/pkg/language"
	"focus-helper/src/pkg/variables"
)

// Persona turns alert text into speech.
type Persona interface {
	GetName() string
	GetText(lm *language.LanguageManager, context string) (string, error)
	ProcessAudio(text string) error
}

func GetPersona(name string, vp *variables.Processor) (Persona, error) {
	switch name {
	case "atc_tower", "":
		return NewATCPersona(vp), nil
	default:
		return nil, fmt.Errorf("persona '%s' not found", name)
	}
}
