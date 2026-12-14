// Package tts speaks through the goboeing synthesizer plugin (gRPC).
package tts

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	goboeing "github.com/brutalzinn/goboeing/client"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const defaultAddr = "127.0.0.1:50051"

// startupWait covers goboeing still starting (focus-helper launches it as a plugin).
const startupWait = 30 * time.Second

var (
	once   sync.Once
	client *goboeing.Client
	dialErr error
)

func get() (*goboeing.Client, error) {
	once.Do(func() {
		addr := os.Getenv("FOCUSHELPER_GOBOEING_ADDR")
		if addr == "" {
			addr = defaultAddr
		}
		client, dialErr = goboeing.Dial(addr)
	})
	return client, dialErr
}

// SynthesizeToFile renders text with goboeing and writes a WAV file.
func SynthesizeToFile(text, path string) error {
	c, err := get()
	if err != nil {
		return fmt.Errorf("goboeing dial: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req := &goboeing.Request{Text: text, Effect: goboeing.EffectCockpit}
	r, err := c.Synthesize(ctx, req)
	for until := time.Now().Add(startupWait); status.Code(err) == codes.Unavailable && time.Now().Before(until); {
		time.Sleep(time.Second)
		r, err = c.Synthesize(ctx, req)
	}
	if err != nil {
		return fmt.Errorf("goboeing TTS failed: %w", err)
	}
	return os.WriteFile(path, r.GetWav(), 0o644)
}
