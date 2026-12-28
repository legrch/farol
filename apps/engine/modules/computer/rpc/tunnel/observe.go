package tunnel

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ComputerTunnelObserve, *computerv1.TunnelObservation]{
	Request: "ComputerTunnelObserve", Response: "ComputerTunnelObservation", Ended: ended[wire.ComputerTunnelObserve],
}

// Observe answers the state, with what the caller asked for: the next item of
// the queue, or one read of the running tunnel. Asked whether a runtime is ready
// it is the owner's health check, which is judged.
func (s *Server) Observe(ctx context.Context, in *computerv1.TunnelObserve) (*computerv1.TunnelObservation, error) {
	if in.Ready != nil {
		return s.check(ctx, in.GetReady())
	}
	seen, err := s.owner.Observe(ctx, service.ObserveQuery{Next: in.GetNext(), Health: in.GetHealth(), Polling: in.GetPolling()})
	if err != nil {
		return nil, err
	}
	return &computerv1.TunnelObservation{State: state(seen.State), Health: health(seen.Health), Polling: polling(seen.Polling),
		Done: done(seen.Done), Report: report(seen.Report)}, nil
}

// check answers a refusal by what it is worth: unavailable is what the sample
// found, refused says nothing about the runtime.
func (s *Server) check(ctx context.Context, runtime string) (*computerv1.TunnelObservation, error) {
	checked, err := s.owner.Check(ctx, service.CheckQuery{Runtime: runtime})
	switch {
	case err != nil:
		return nil, err
	case checked.Refused != "" && checked.Evidence:
		return nil, unavailable(checked.Refused)
	case checked.Refused != "":
		return nil, refused(checked.Refused)
	}
	return &computerv1.TunnelObservation{State: state(checked.State), Ready: &checked.Ready, Verdict: optional(string(checked.Verdict)),
		Polling: polling(checked.Polling)}, nil
}
