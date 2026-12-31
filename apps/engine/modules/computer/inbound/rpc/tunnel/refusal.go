package tunnel

import (
	"context"
	"errors"

	"github.com/legrch/farol/pkg/envelope"
)

// declined is what the owner did not answer with: refused, or unavailable where
// a sample of the runtime found it.
type declined struct{ status, code string }

func (d declined) Error() string {
	return d.status + ": " + d.code
}

func refused(code string) error {
	return declined{"refused", code}
}

func unavailable(code string) error {
	return declined{"unavailable", code}
}

// refusal passes every other failure on: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	var told declined
	if errors.As(err, &told) {
		return &envelope.Outcome{Status: told.status, Code: told.code}, nil
	}
	return nil, err
}

// ended answers a call that ended before the owner was asked. Nothing was done;
// the desktop reads it as unknown.
func ended[Body any](*Body) error {
	return context.Canceled
}
