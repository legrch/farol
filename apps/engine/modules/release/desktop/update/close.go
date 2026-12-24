package update

import (
	"context"
	"errors"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// closeBound is how long the core's release waits for the drain. The channel is
// lost by then, so nothing outside the core is waited for.
const closeBound = 5 * time.Second

// close is the desktop's Close: it stops new work and waits for what was issued,
// which the desktop still performs and answers. Every caller joins the one
// close.
func (a *Adapter) close() desktop.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*desktop.Outcome, error) {
		_, err := s.Close(ctx, owner.CloseCommand{})
		return completed(err)
	})
}

// Shutdown is the updater's step of the core's close. The pipe is gone or about
// to be, so it ends the channel first, then closes the service within
// closeBound. It returns the unconfirmed close of an abandoned write, which is
// never reported as clean. Nothing about updates is written here.
func (a *Adapter) Shutdown() error {
	a.mu.Lock()
	a.shut = true
	service, detach := a.service, a.detach
	a.detach = nil
	a.mu.Unlock()
	if service == nil {
		return nil
	}
	if detach != nil && !detach() {
		<-a.detached
	}
	a.lose()
	ctx, cancel := context.WithTimeout(context.Background(), closeBound)
	defer cancel()
	_, err := service.Close(ctx, owner.CloseCommand{})
	select {
	case <-a.initialized:
		return err
	case <-ctx.Done():
		return errors.Join(err, ctx.Err())
	}
}
