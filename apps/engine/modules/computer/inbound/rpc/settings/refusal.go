package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/pkg/envelope"
)

var (
	// errRequest is a request that the wire admits and the owner is not asked for.
	errRequest = errors.New("invalid request of the settings document")
	// errQuiet is a wait that a retiring owner ended.
	errQuiet = errors.New("the settings document is quiet")
	// errUnsettled is a settled state that there was none of by the caller's time.
	errUnsettled = errors.New("the settings document is not settled")
)

// refusal passes every other failure on: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	switch {
	case errors.Is(err, errRequest):
		return envelope.InvalidRequest()
	case errors.Is(err, errQuiet):
		return &envelope.Outcome{Status: "unavailable", Code: "settings_document_quiet"}, nil
	case errors.Is(err, errUnsettled):
		return &envelope.Outcome{Status: "unavailable", Code: "settings_document_unsettled"}, nil
	}
	return nil, err
}

// ended answers a call that ended before the owner was asked. An effect's operation
// ID is spent by then, so what became of it is not known by it.
func ended[Body any](*Body) error {
	return context.Canceled
}
