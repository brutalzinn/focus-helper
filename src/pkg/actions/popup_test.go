package actions

import (
	"testing"

	"focus-helper/src/pkg/models"
)

// POPUP was removed together with the GTK dependency.
func TestPopupActionIsGone(t *testing.T) {
	Init(newTestState(t))
	if err := Execute(models.ActionConfig{Type: "POPUP"}); err == nil {
		t.Fatal("POPUP should be rejected as an unknown action")
	}
}
