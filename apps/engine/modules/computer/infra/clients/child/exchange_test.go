//go:build darwin || linux

package child

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/ipc"
)

// A request that was given up does not leave its answer to the next one.
func TestALateAnswerIsPassedOver(t *testing.T) {
	engine, _ := start(t, "late")
	ctx := within(t)
	if _, err := engine.Greet(ctx); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := engine.Flush(short); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	if err := engine.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}

// An outcome of another request, operation, profile or backend confirms nothing,
// though it comes under the ID that was asked.
func TestACrossedAnswerIsNotTaken(t *testing.T) {
	invalid := func(err error) bool {
		said, ok := err.(*failure.Error)
		return ok && said.Code() == codeAnswer
	}
	for _, crossed := range []string{"request", "operation", "profile", "generation"} {
		engine, _ := start(t, crossed+" at core.handshake")
		if _, err := engine.Greet(within(t)); !invalid(err) {
			t.Error(crossed, "handshake:", err)
		}
		engine, _ = start(t, crossed+" at core.fresh.close")
		if _, err := engine.Greet(within(t)); err != nil {
			t.Fatal(err)
		}
		if err := engine.Drain(within(t)); !invalid(err) {
			t.Error(crossed, "close:", err)
		}
	}
}

// A signal between two steps is not followed by the next one.
func TestNothingIsAskedAfterTheEndOfItsTime(t *testing.T) {
	engine, said := connected(t, "serving", clientport.HostFacts{Home: "/home"})
	over, cancel := context.WithCancel(context.Background())
	cancel()
	if err := engine.Connect(over); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	engine.CloseInput()
	exit(t, engine)
	if strings.Contains(said.String(), "computer.connector.start") {
		t.Fatal(said)
	}
}

// An engine that reads nothing holds back neither the request nor the next one.
func TestAnEngineThatDoesNotReadIsGivenUpInTime(t *testing.T) {
	engine, _ := start(t, "deafened")
	if _, err := engine.Greet(within(t)); err != nil {
		t.Fatal(err)
	}
	for _, request := range []func(context.Context) error{engine.Flush, func(ctx context.Context) error {
		// More than the pipe holds.
		return engine.Tell(ctx, clientport.HostFacts{Home: "/" + strings.Repeat("h", ipc.MaxFrameBytes/2)})
	}} {
		limit, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		if err := request(limit); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		cancel()
	}
	if err := engine.Disconnect(within(t), time.Now()); !errors.Is(err, clientport.ErrEngineSilent) {
		t.Fatal(err)
	}
	engine.CloseInput()
	engine.Kill()
	exit(t, engine)
}
