package plugin

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestConnectionRoundTripIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focushelper", "rchat-connection.json")
	want := Connection{URL: "https://acme.rchat.test", Token: "tok", SigningKey: "key", AgentID: "a-1", AgentName: "Focus Helper"}
	if err := SaveConnection(path, &want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConnection(path)
	if err != nil || got == nil || *got != want {
		t.Fatalf("LoadConnection = %+v, %v; want %+v", got, err, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no POSIX permission bits.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestLoadConnectionMissingFile(t *testing.T) {
	c, err := LoadConnection(filepath.Join(t.TempDir(), "absent.json"))
	if c != nil || err != nil {
		t.Fatalf("LoadConnection = %+v, %v; want nil, nil", c, err)
	}
}

func TestClearConnectionIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if err := SaveConnection(path, &Connection{URL: "https://acme.rchat.test", Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if err := ClearConnection(path); err != nil {
			t.Fatalf("clear #%d: %v", i+1, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("clear #%d: file still there (%v)", i+1, err)
		}
	}
}
