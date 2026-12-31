package tunnel

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Before any call built an owner a client may still have been left, so a Stop
// asks about it and builds nothing.
func TestAStopWithoutAnOwnerAsksAboutAClientThatWasLeft(t *testing.T) {
	left := errors.New("held")
	stopping := New(Dependencies{Build: func(tunnel.Host, func(tunnel.Report)) (client.Tunnel, error) {
		t.Error("an owner was built")
		return nil, errors.New("built")
	}, UnownedAt: func(string) error { return left }})
	t.Cleanup(func() { _ = stopping.Shutdown(func() {}) })
	if err := stopping.Stop(); !errors.Is(err, left) {
		t.Fatal(err)
	}
	if err := stopping.Left(t.Context()); !errors.Is(err, left) {
		t.Fatal(err)
	}
	// Nobody holds the client's lock: a first key is not refused for a host
	// that the desktop has not named yet.
	left = nil
	if err := stopping.Left(t.Context()); err != nil {
		t.Fatal(err)
	}
}
