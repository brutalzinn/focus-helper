package config

import (
	"reflect"
	"testing"
)

// The built-in defaults must match the shipped profiles.json alert levels.
func TestDefaultAlertLevelsMatchProfilesJSON(t *testing.T) {
	profiles, err := LoadProfiles("../../../profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	want := profiles[0].AlertLevels
	got := DefaultProfile().AlertLevels
	if !reflect.DeepEqual(got, want) {
		t.Errorf("default alert levels differ from profiles.json\n got: %+v\nwant: %+v", got, want)
	}
}
