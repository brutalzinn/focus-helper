package capacity

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime-state.json")
	store := NewStore(path)

	if got := store.Load(); got.Mode != ModeNormal {
		t.Fatalf("missing file should load as normal, got %v", got.Mode)
	}

	expires := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	want := ModeState{Mode: ModeReduced, Reason: "low sleep", SetAt: time.Now().UTC().Truncate(time.Second), ExpiresAt: &expires}
	if err := store.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got := store.Load()
	if got.Mode != want.Mode || got.Reason != want.Reason {
		t.Errorf("round trip mismatch: got %+v, want %+v", got, want)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Errorf("expires_at mismatch: got %v, want %v", got.ExpiresAt, expires)
	}
}

func TestStoreCorruptFileFallsBackToNormal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime-state.json")
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path)
	if got := store.Load(); got.Mode != ModeNormal {
		t.Errorf("corrupt file should fall back to normal, got %v", got.Mode)
	}
}
