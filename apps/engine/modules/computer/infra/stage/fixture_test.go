package stage

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
)

func TestFixtureOwnerLendsNothingAndCloseJoinsItsActiveAttempt(t *testing.T) {
	if err := (Fixture{}).Owner().Run(context.Background(), func(context.Context, int, port.Root) error { return nil }); err == nil {
		t.Fatal("fixture owner lent")
	}
	active := make(chan struct{})
	o := Fixture{Active: active}.Owner()
	if FixtureClosing(o) {
		t.Fatal("fresh owner closing")
	}
	closed := make(chan error, 1)
	go func() { closed <- o.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for !FixtureClosing(o) {
		if time.Now().After(deadline) {
			t.Fatal("close did not begin")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-closed:
		t.Fatal("closed before the active attempt ended", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(active)
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}
