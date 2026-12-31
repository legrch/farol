package settings

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.SettingsDocumentNext, *computerv1.SettingsState]{
	Request: "SettingsDocumentNext", Response: "SettingsDocumentState", Ended: ended[wire.SettingsDocumentNext],
}

// Next answers the state after the one the caller has, or the present one at the
// deadline. Asked for a settled state, it answers the one behind every change under
// way.
func (s *Server) Next(ctx context.Context, in *computerv1.SettingsDocumentNext) (*computerv1.SettingsState, error) {
	until, err := exchange.Deadline(in.GetDeadlineMillis())
	if err != nil {
		return nil, errRequest
	}
	waiting, done := context.WithDeadline(ctx, until)
	defer done()
	shown := s.owner.Next(waiting, in.GetAfter(), in.GetSettled())
	switch {
	case shown.Quiet:
		return nil, errQuiet
	case shown.Unsettled:
		return nil, errUnsettled
	}
	return state(shown.Shown), nil
}
