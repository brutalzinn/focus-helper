package capacity

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestNotifyCrisisPostsPayload(t *testing.T) {
	var mu sync.Mutex
	var got crisisPayload
	received := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		json.NewDecoder(r.Body).Decode(&got)
		mu.Unlock()
		close(received)
	}))
	defer server.Close()

	n := NewNotifier(server.URL)
	at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	n.NotifyCrisis("overloaded", at)

	select {
	case <-received:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for notification POST")
	}

	mu.Lock()
	defer mu.Unlock()
	if got.Mode != ModeCrisis || got.Reason != "overloaded" {
		t.Errorf("unexpected payload: %+v", got)
	}
}

func TestNotifyCrisisDoesNotBlockOnFailure(t *testing.T) {
	n := NewNotifier("http://127.0.0.1:1") // nothing listening
	done := make(chan struct{})
	go func() {
		n.NotifyCrisis("x", time.Now())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatal("NotifyCrisis should return immediately without waiting for the POST")
	}
}

func TestNotifyCrisisNoopWithoutURL(t *testing.T) {
	n := NewNotifier("")
	n.NotifyCrisis("x", time.Now()) // must not panic
}
