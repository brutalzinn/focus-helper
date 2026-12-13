// Package youtube gets YouTube audio through the goyoutube plugin (gRPC).
package youtube

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	goyoutube "github.com/brutalzinn/goyoutube/client"
)

const defaultAddr = "127.0.0.1:50052"

var (
	once    sync.Once
	client  *goyoutube.Client
	dialErr error
)

func get() (*goyoutube.Client, error) {
	once.Do(func() {
		addr := os.Getenv("FOCUSHELPER_GOYOUTUBE_ADDR")
		if addr == "" {
			addr = defaultAddr
		}
		client, dialErr = goyoutube.Dial(addr)
	})
	return client, dialErr
}

// FetchToFile asks goyoutube for the audio of url (optionally cut to
// startAt..endAt) and writes it to path.
func FetchToFile(ctx context.Context, url, startAt, endAt, path string) error {
	c, err := get()
	if err != nil {
		return fmt.Errorf("goyoutube dial: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	r, err := c.Fetch(ctx, &goyoutube.Request{Url: url, StartAt: startAt, EndAt: endAt})
	if err != nil {
		return fmt.Errorf("goyoutube fetch: %w", err)
	}
	return os.WriteFile(path, r.Audio, 0o644)
}
