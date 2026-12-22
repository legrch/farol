package route

import (
	"context"
	"errors"
	"time"

	owner "github.com/legrch/farol/modules/chat/app/services/route"
)

// closeWait bounds Seal. Every port call of the turn service is bounded, and a
// Stop that is out ends with the close, so a turn in flight ends well inside it.
const closeWait = 30 * time.Second

// ErrOpen: something the turn service waits for has not answered. It takes no
// new work and is not proven closed.
var ErrOpen = errors.New("route_turn_close_unconfirmed")

// Seal closes the turn service and is nil only when the close is confirmed. A
// launch without a service has nothing to close.
func Seal(ctx context.Context, service *owner.Service) error {
	if service == nil {
		return nil
	}
	ctx, stop := context.WithTimeout(ctx, closeWait)
	defer stop()
	result, err := service.Close(ctx, owner.CloseCommand{})
	if err != nil {
		return err
	}
	if !result.Confirmed {
		return ErrOpen
	}
	return nil
}
