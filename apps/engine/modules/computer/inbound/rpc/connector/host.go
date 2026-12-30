package connector

import (
	"context"
	"slices"
	"time"

	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
)

// Owned refuses a composition that lacks one of its concrete owners.
// Composition reports each one's presence before it is boxed into a port.
func Owned(present ...bool) error {
	if slices.Contains(present, false) {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// ChatHost is what composition reads of the Chat host whose turns the read
// intents of a root become.
type ChatHost struct {
	Facade bool
	Peer   wire.Context
	Owner  string
}

// Serves refuses a Chat host without its facade, or one of another backend or
// owner than the Computer root.
func (h ChatHost) Serves(peer wire.Context, owner string) error {
	if !h.Facade || h.Peer != peer || h.Owner != owner {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// Shutdown gives the desktop connector five seconds to finish.
func Shutdown(settle func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return settle(ctx)
}

// Settle joins the log before asking the current session to shut down.
// A partially composed connector can own a log before it has a session.
func Settle[A any](ctx context.Context, closeLog func(), current func() *sessionsvc.Service[A]) error {
	closeLog()
	return desktoplifetime.Owned(current(), func(s *sessionsvc.Service[A]) error {
		_, err := s.Shutdown(ctx, sessionsvc.ShutdownCommand{})
		return err
	})()
}

// CompositionFailure keeps internal owner and journal failures inside Computer.
func CompositionFailure(err error) error {
	if err != nil {
		return workspacect.StoreUnavailable()
	}
	return nil
}
