package utils

import "testing"

// Only one focus-helper may run, so two never speak over each other.
func TestSingleInstance(t *testing.T) {
	addr := "127.0.0.1:50099"
	first, err := SingleInstance(addr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SingleInstance(addr); err == nil {
		t.Fatal("second instance was allowed")
	}
	first.Close()
	again, err := SingleInstance(addr)
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	again.Close()
}
