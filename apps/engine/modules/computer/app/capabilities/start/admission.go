package start

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// checkStops checks the owner's holds and reports a released Stop to forget
// only after a successful start. An empty Outcome lets preparation continue.
func (a *attempt) checkStops(intent connector.StartIntent) (bool, capabilityport.ConnectionAnswer) {
	deps := a.s.deps
	if !a.recovered() || !deps.Slot.Claimed() || !deps.Reservation.Stands(a.kept) {
		return false, a.end(domain.ErrConnectorAuthority)
	}
	if deps.Desktop.Facts().Closed {
		return false, a.end(domain.ErrConnectorStart)
	}
	// An original stop can be pending before any record of a change: no start
	// crosses it.
	stops, err := deps.Stops.Status(a.kept)
	if err != nil || stops.Pending() {
		// The reservation is held, so no change is under way that would finish a
		// pending one: the owner is told what does.
		if stops.Pending() && !intent.Automatic() {
			return false, a.end(codeStopUnfinished)
		}
		return false, a.end(domain.ErrConnectorAuthority)
	}
	// Unfinished and not pending is released: it binds no owner. The change it
	// cut short was his, and whether the connector runs over what it left,
	// nothing but his own start decides.
	released := stops.Unfinished()
	if released && intent.Automatic() {
		a.withdrawSaved()
		return false, a.end(domain.ErrConnectorStopUnconfirmed)
	}
	if !a.permitted() {
		return false, a.withdrawn()
	}
	return released, capabilityport.ConnectionAnswer{}
}

func (a *attempt) admit(intent connector.StartIntent) capabilityport.ConnectionAnswer {
	s, deps := a.s, a.s.deps
	// The Stops are ordered from admission on: one asked from here on outranks the
	// preparation. A Stop that nobody confirmed restricts a new start; a repair
	// stops and confirms again. A recovery did both before its own stop.
	if intent != connector.RecoverAfterLoss {
		var err error
		if a.seen, err = deps.Lifecycle.Revision(a.kept); err != nil || !intent.Repairs() && !s.confirmed(a.kept) {
			return a.end(domain.ErrConnectorStopUnconfirmed)
		}
	}
	held, _, _ := s.held(a.kept)
	refusal := connector.AdmitStart(held, connector.StartGate{
		OriginalStopClear: true,
		Unresolved:        s.unresolved(),
		Withheld:          deps.Records.Withheld(a.kept),
		Fence:             s.deps.Recovery.Fence(),
		Running:           deps.Tunnel.State().Running,
		Repair:            intent.Repairs(),
	})
	if refusal != nil {
		return a.end(domain.ConnectorRefusal(refusal.Error()))
	}
	return capabilityport.ConnectionAnswer{}
}

func (a *attempt) checkLimit(intent connector.StartIntent) capabilityport.ConnectionAnswer {
	deps := a.s.deps
	// Asked before anything is stopped, so that the limit is a certain refusal:
	// also where a recovery already stopped what it lost, and recorded that.
	// The question may wait behind the session's work: a Stop ends the wait.
	reopens := deps.Session.LimitReached(a.ctx)
	if !a.permitted() {
		return a.withdrawn()
	}
	if reopens != nil {
		limited := answer(connector.RecordRefused, capabilityport.CodeStartLimit)
		limited.RetryAt = *reopens
		return limited
	}
	// The connector may be what ends the core each time. What the lost one ran
	// does not run any more, and only the owner starts it again.
	if intent.Resumes() && !a.s.succession() {
		a.withdrawSaved()
		return a.end(domain.ErrConnectorRecovery)
	}
	return capabilityport.ConnectionAnswer{}
}
