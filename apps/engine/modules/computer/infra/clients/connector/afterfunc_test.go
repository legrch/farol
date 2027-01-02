package connector

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestTheConnectionReleasesOnlyTheHoldStillNamed(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	released := make(chan struct{})
	timers := Holds{}
	stop := timers.AfterFunc(ctx, clientport.AfterFuncParams{Release: func() { t.Error("released a forgotten hold") }})
	if !stop() {
		t.Fatal("lost the hold before cancellation")
	}
	timers.AfterFunc(ctx, clientport.AfterFuncParams{Release: func() { close(released) }})
	cancel()
	select {
	case <-released:
	case <-t.Context().Done():
		t.Fatal("the connection left its hold behind")
	}
}
