//go:build darwin || linux

package boundary

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestNativeProcessWaitNeedsAnObservedExit(t *testing.T) {
	for _, exited := range []bool{true, false} {
		p := &nativeProcess{
			done:   make(chan struct{}),
			exited: exited,
		}
		close(p.done)
		if err := p.Wait(context.Background()); errors.Is(err, domain.ErrUnknown) == exited {
			t.Fatal("collector end was read as", err, "with exit", exited)
		}
	}
}
