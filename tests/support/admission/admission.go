// Package admission holds a connector session's one admission for a test which
// must prove that an operation waits for it. It asks the session's own Settle,
// which takes the admission and then asks the composition's Stop restriction:
// the Settle waits there until the release and is answered restricted, so it
// ends refused and changes nothing.
package admission

import (
	"context"
	"sync"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

type key struct{}

// gate is one held Settle: entered closes once it has the admission, and free
// lets it go on.
type gate struct {
	entered chan struct{}
	free    chan struct{}
}

type restriction struct {
	repoport.StopRestriction
}

func (r restriction) StopRestricted(ctx context.Context) (bool, error) {
	if held, ok := ctx.Value(key{}).(gate); ok {
		close(held.entered)
		<-held.free
		return true, nil
	}
	return r.StopRestriction.StopRestricted(ctx)
}

// Restriction is the composition's Stop restriction through which Hold holds the
// admission. Without a restriction there is none.
func Restriction(composed repoport.StopRestriction) repoport.StopRestriction {
	if composed == nil {
		return nil
	}
	return restriction{composed}
}

// Session is what Hold asks of the session composed over Restriction.
type Session interface {
	Settle(context.Context, bool) error
}

// Hold takes the admission and returns its release, which returns once the
// admission is free again. A context that is nil or has ended, or that ends
// while waiting, is refused with the session's refusal and takes nothing.
func Hold(ctx context.Context, session Session) (release func(), err error) {
	held := gate{
		entered: make(chan struct{}),
		free:    make(chan struct{}),
	}
	if ctx != nil {
		ctx = context.WithValue(ctx, key{}, held)
	}
	done := make(chan error, 1)
	go func() { done <- session.Settle(ctx, false) }()
	select {
	case <-held.entered:
		return sync.OnceFunc(func() {
			close(held.free)
			<-done
		}), nil
	case err := <-done:
		return nil, err
	}
}
