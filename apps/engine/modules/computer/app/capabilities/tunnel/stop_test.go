package tunnel

import (
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Before any call built an owner a client may still have been left, so a Stop
// asks about it and builds nothing.
func TestAStopWithoutAnOwnerAsksAboutAClientThatWasLeft(t *testing.T) {
	left := errors.New("held")
	stopping := New(Deps{
		Factory: unowned(func(string) error { return left }),
	})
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

type unowned func(string) error

func (u unowned) Unowned(root string) error {
	return u(root)
}

func (unowned) Held(string) bool {
	return false
}

func (unowned) Build(clientport.BuildParams) (clientport.Tunnel, error) {
	panic("unexpected build")
}
