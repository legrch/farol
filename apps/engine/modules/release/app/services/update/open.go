package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// OpenCommand names the optional ports the desktop has.
type OpenCommand struct{ Ports rules.Ports }

// Open builds the one updater over the ports the desktop has and starts its one
// initialize, which waits for effects that the desktop performs. The open that
// built it waits until initialize ended; giving up stops nothing. A later one
// with the same ports answers what there is at once.
func (l *Lifetime) Open(ctx context.Context, command OpenCommand) (*Standing, error) {
	built, err := l.build(command.Ports)
	if err != nil {
		return nil, err
	}
	if built {
		select {
		case <-l.initialized:
			if l.failure != nil {
				return nil, l.failure
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return l.Status(ctx, StatusQuery{})
}

// build makes the updater, once, and says whether this call did.
func (l *Lifetime) build(ports rules.Ports) (bool, error) {
	l.mu.lock()
	defer l.mu.unlock()
	switch {
	case l.lost:
		return false, ErrUnavailable
	case l.service != nil && l.ports != ports:
		return false, ErrPortsMismatch
	case l.service != nil:
		return false, nil
	}
	generation, err := l.deps.NewID()
	if err != nil {
		return false, ErrUnavailable
	}
	service, err := NewOwner(ports, l.deps.Clock, l.deps.Timers, l.deps.Gate, l.deps.Keeper, generation)
	if err != nil {
		return false, err
	}
	l.service, l.ports = service, ports
	// Only the updater ends this: by completing it, or with the channel.
	go func() {
		defer close(l.initialized)
		_, l.failure = service.Initialize(context.Background(), InitializeCommand{})
	}()
	close(l.opened)
	return true, nil
}
