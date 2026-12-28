package delivery

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and no kind of work takes.
var errRequest = errors.New("release_delivery_request_invalid")

// refusal maps what the service refused: nothing was begun by it. Every other error
// stays unknown.
func refusal(err error) (*envelope.Outcome, error) {
	switch {
	case errors.Is(err, errRequest):
		return envelope.InvalidRequest()
	case errors.Is(err, work.ErrBusy):
		return refused("update_delivery_busy")
	case errors.Is(err, work.ErrUnavailable):
		return refused("update_delivery_unavailable")
	case errors.Is(err, work.ErrOtherWork):
		return refused("update_delivery_other_work")
	}
	return nil, err
}

// ended answers a call that ended before the service was asked: nothing was done,
// and the desktop reads it as unknown.
func ended[Body any](*Body) error { return context.Canceled }

func refused(code string) (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "refused", Code: code}, nil
}
