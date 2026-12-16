// Package magi asks the Magi decision plugin (gRPC) what focus-helper should do.
package magi

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	magipb "magi/gen"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

const defaultAddr = "127.0.0.1:50111"

// Decision is Magi's verdict for one scenario.
type Decision struct {
	Status   string
	Answer   string
	Summary  string
	Action   string
	Executed bool
	Rounds   int32
}

// Client talks only to Magi's gateway Decision gRPC service (default :50111).
// The three brain services are internal to Magi and are never dialed here.
type Client struct {
	conn *grpc.ClientConn
	api  magipb.DecisionClient
}

// Dial connects to a Magi gateway, e.g. "127.0.0.1:50111".
func Dial(addr string) (*Client, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, api: magipb.NewDecisionClient(conn)}, nil
}

// Decide runs one Protocol 111 deliberation for scenario.
func (c *Client) Decide(ctx context.Context, scenario string) (*Decision, error) {
	r, err := c.api.Decide(ctx, &magipb.DecideRequest{Scenario: scenario})
	if err != nil {
		return nil, err
	}
	return &Decision{
		Status:   r.GetStatus(),
		Answer:   r.GetAnswer(),
		Summary:  r.GetSummary(),
		Action:   r.GetAction(),
		Executed: r.GetExecuted(),
		Rounds:   r.GetRounds(),
	}, nil
}

func (c *Client) Close() error { return c.conn.Close() }

var (
	once    sync.Once
	client  *Client
	dialErr error
)

func get() (*Client, error) {
	once.Do(func() {
		addr := os.Getenv("FOCUSHELPER_MAGI_ADDR")
		if addr == "" {
			addr = defaultAddr
		}
		client, dialErr = Dial(addr)
	})
	return client, dialErr
}

// Ask consults Magi with scenario. It waits briefly while the plugin starts.
func Ask(ctx context.Context, scenario string) (*Decision, error) {
	c, err := get()
	if err != nil {
		return nil, fmt.Errorf("magi dial: %w", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		d, err := c.Decide(ctx, scenario)
		if err == nil || status.Code(err) != codes.Unavailable || time.Now().After(deadline) || ctx.Err() != nil {
			return d, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// ResetClient clears the cached connection (used by tests).
func ResetClient() {
	once = sync.Once{}
	if client != nil {
		_ = client.Close()
	}
	client = nil
	dialErr = nil
}

// Timeout covers one Magi deliberation (three local LLM calls per round).
const Timeout = 3 * time.Minute
