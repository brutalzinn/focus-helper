package persona

import (
	"testing"

	"focus-helper/src/pkg/variables"
)

func TestATCPersona_GetText(t *testing.T) {
	p := NewATCPersona(variables.NewProcessor())
	got, err := p.GetText(nil, "Runway zero five closed.")
	if err != nil {
		t.Fatalf("GetText: %v", err)
	}
	if got != "Runway zero five closed." {
		t.Errorf("got %q", got)
	}
}
