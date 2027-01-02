package connection

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ComputerConnectorObserve, *computerv1.ConnectorObserved]{
	Response: "ComputerConnectorObserved",
}

// Observe answers the state once it is later than the one asked about, or the
// current one at the deadline.
func (s *Server) Observe(ctx context.Context, in *computerv1.ConnectorObserve) (*computerv1.ConnectorObserved, error) {
	until, err := exchange.Deadline(in.GetDeadlineMillis())
	if err != nil {
		return nil, invocation.ErrRequest
	}
	waiting, done := context.WithDeadline(ctx, until)
	defer done()
	seen := s.owner.Watch(waiting, in.GetAfter())
	reports := make([]*computerv1.ConnectorReport, 0, len(seen.Reports))
	for _, report := range seen.Reports {
		reports = append(reports, &computerv1.ConnectorReport{
			Sequence:            report.Sequence,
			Binding:             binding(report.Binding),
			ComputerGeneration:  report.ComputerGeneration,
			ConnectorGeneration: report.ConnectorGeneration,
			Code:                text(report.Code),
			Disposition:         optional(report.Disposition),
		})
	}
	var stops *uint64
	if seen.OwnerStops > 0 {
		stops = &seen.OwnerStops
	}
	return &computerv1.ConnectorObserved{
		Sequence:          seen.Sequence,
		OwnerStops:        stops,
		Step:              optional(string(seen.Step)),
		Outcome:           optional(statuses[seen.Outcome]),
		Running:           seen.Running,
		Unresolved:        seen.Unresolved,
		Starting:          seen.Starting,
		Busy:              seen.Busy,
		Reserved:          seen.Reserved,
		RuntimeGeneration: optional(seen.Runtime),
		Session:           session(seen.Session),
		Folder:            optional(string(seen.Folder)),
		Restoring:         seen.Restoring,
		EarlierClient:     optional(string(seen.Earlier)),
		KeepsStopping:     seen.KeepsStopping,
		Restarts:          restarts(seen.Restarts),
		Reports:           reports,
	}, nil
}
