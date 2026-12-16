package magi

import (
	"context"
	"net"
	"testing"
	"time"

	magipb "magi/gen"

	"google.golang.org/grpc"
)

type fakeDecision struct {
	magipb.UnimplementedDecisionServer
	gotScenario string
	resp        *magipb.DecideResponse
}

func (f *fakeDecision) Decide(_ context.Context, req *magipb.DecideRequest) (*magipb.DecideResponse, error) {
	f.gotScenario = req.GetScenario()
	return f.resp, nil
}

func TestClientDecide(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeDecision{resp: &magipb.DecideResponse{
		Status: "consensus", Answer: "Take a break.", Summary: "agreed",
		Action: "trigger_alert", Executed: true, Rounds: 2,
	}}
	gs := grpc.NewServer()
	magipb.RegisterDecisionServer(gs, fake)
	go gs.Serve(lis)
	defer gs.Stop()

	c, err := Dial(lis.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := c.Decide(ctx, "user has not stopped")
	if err != nil {
		t.Fatal(err)
	}
	if fake.gotScenario != "user has not stopped" {
		t.Errorf("scenario = %q", fake.gotScenario)
	}
	if got.Status != "consensus" || got.Answer != "Take a break." || got.Action != "trigger_alert" || !got.Executed || got.Rounds != 2 {
		t.Errorf("decision = %+v", got)
	}
}
