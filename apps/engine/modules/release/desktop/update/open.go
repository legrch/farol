package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// open builds the one service of this lifetime over the ports the desktop has
// and starts its one initialize, which waits for effects and so runs beside
// next. The open that built it answers once initialize ended, or pending at its
// deadline. A later one with the same ports answers the current state at once.
func (a *Adapter) open() envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ReleaseUpdateOpen
		if !effect(r, "ReleaseUpdateOpen", &body) {
			return envelope.InvalidRequest()
		}
		bounded, cancel, ok := bound(ctx, r)
		if !ok {
			return envelope.InvalidRequest()
		}
		defer cancel()
		service, built, err := a.start(ctx, ports(body.Ports))
		if err != nil {
			return failed(err)
		}
		if service == nil {
			return refused(codePortsMismatch)
		}
		if built {
			select {
			case <-a.initialized:
				if a.failure != nil {
					return failed(a.failure)
				}
			case <-bounded.Done():
				return failed(bounded.Err())
			}
		}
		return a.state(service)
	}}
}

// start returns the service of this lifetime and whether this call built it.
// Other ports than the first get none. pipe is the context of the connection
// the request arrived on, the only way to the desktop: once it ends, no effect
// can be performed or answered again.
func (a *Adapter) start(pipe context.Context, ports rules.Ports) (*owner.Service, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.lost || a.shut:
		return nil, false, owner.ErrUnavailable
	case a.service != nil && a.ports != ports:
		return nil, false, nil
	case a.service != nil:
		return a.service, false, nil
	}
	generation := make([]byte, 16)
	if _, err := rand.Read(generation); err != nil {
		return nil, false, owner.ErrUnavailable
	}
	service, err := owner.NewOwner(ports, a.dependencies.Clock, a.dependencies.Timers, a.dependencies.Gate, a.dependencies.Keeper, hex.EncodeToString(generation))
	if err != nil {
		return nil, false, err
	}
	a.service, a.ports = service, ports
	a.detach = context.AfterFunc(pipe, func() {
		defer close(a.detached)
		a.lose()
	})
	// Only the service ends this: by completing it, or with the channel.
	go func() {
		defer close(a.initialized)
		_, a.failure = service.Initialize(context.Background(), owner.InitializeCommand{})
	}()
	close(a.opened)
	return service, true, nil
}
