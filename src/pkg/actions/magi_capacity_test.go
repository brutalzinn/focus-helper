package actions

import (
	"strings"
	"testing"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/state"
)

func TestBuildMagiScenarioIncludesCapacityStatusLine(t *testing.T) {
	t.Cleanup(func() { SetCapacityStatusLineFn(nil) })
	SetCapacityStatusLineFn(func() string { return "capacity_mode=reduced (reason=\"low sleep\")" })

	st := state.NewAppState(state.AppStateDependencies{AppConfig: &models.Config{}})
	got := BuildMagiScenario(st, "headline")
	if !strings.Contains(got, "capacity_mode=reduced") {
		t.Errorf("scenario missing capacity status line:\n%s", got)
	}
}

func TestBuildMagiScenarioOmitsCapacityLineWhenUnset(t *testing.T) {
	SetCapacityStatusLineFn(nil)
	st := state.NewAppState(state.AppStateDependencies{AppConfig: &models.Config{}})
	got := BuildMagiScenario(st, "headline")
	if strings.Contains(got, "capacity_mode=") {
		t.Errorf("scenario should omit capacity line when unset:\n%s", got)
	}
}
