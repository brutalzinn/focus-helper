package persona

import (
	"fmt"

	"focus-helper/src/pkg/language"
	"focus-helper/src/pkg/variables"
)

type DisplayContent struct {
	Type    string         `json:"type"`
	Value   string         `json:"value"`
	Options map[string]any `json:"options,omitempty"`
}

type Persona interface {
	GetName() string

	GetSystemPrompt(lm *language.LanguageManager) string

	GetConfirmWord(lm *language.LanguageManager) string

	GetPrompt(lm *language.LanguageManager, context string) (string, error)

	GetText(lm *language.LanguageManager, context string) (string, error)

	ProcessAudio(prompt string) error
}

type VisualPersona interface {
	GetDisplayWarn(context string) (*DisplayContent, error)
}

func GetPersona(name string, vp *variables.Processor) (Persona, error) {
	switch name {
	case "atc_tower":
		return NewATCPersona(vp), nil
	case "kitt":
		return NewKittPersona(vp), nil
	default:
		return nil, fmt.Errorf("persona '%s' not found", name)
	}
}
