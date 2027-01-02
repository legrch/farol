package start

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

func (a *attempt) endSession(intent connector.StartIntent) capabilityport.ConnectionAnswer {
	s, deps := a.s, a.s.deps
	// A repair ends what is there; so does a start over the session which one
	// with a client that is gone left open.
	binding := deps.Session.Binding()
	if spent := binding != nil && *binding == s.spent; intent.Repairs() || spent {
		if !a.permitted() {
			return a.withdrawn()
		}
		ended := connector.EndedByChange
		if !intent.Repairs() {
			ended = connector.EndedByLoss
		}
		switch _, end := s.halt(a.ctx, ended, &a.seen); end {
		case haltConfirmed:
			a.effected = true
		case haltYielded:
			return a.withdrawn()
		default:
			return a.unknown(end.unconfirmed())
		}
	}
	return capabilityport.ConnectionAnswer{}
}

func (a *attempt) publishStop(intent connector.StartIntent) capabilityport.ConnectionAnswer {
	deps := a.s.deps
	// A drained runtime holds no live proof, and it is what a start that is
	// refused below still owes: an automatic start leaves it saved.
	held, _, shown := a.s.held(a.kept)
	if owed := !intent.Repairs() && shown && connector.Drained(held); (intent.Repairs() || intent.Resumes()) && !owed {
		if !a.permitted() {
			return a.withdrawn()
		}
		recorded := a.note(deps.Records.Record(a.kept, request.Stopped(connector.Stop{Purpose: connector.StopRequested}, deps.Now())))
		if recorded.Status != connector.RecordDone {
			// Only a repair has stopped something here.
			if intent.Repairs() {
				return a.unrecorded(recorded)
			}
			return a.failed(recorded)
		}
	}
	return capabilityport.ConnectionAnswer{}
}

// withdrawSaved publishes the stop of a runtime that an earlier run saved as
// running, before an automatic start is refused for good: it does not run, and
// the window offers Connect only over a runtime that is not saved as ready. It
// is the publication every automatic start makes before it launches. A drained
// runtime already says that nothing runs, and a write that does not land leaves
// the refusal as it is.
func (a *attempt) withdrawSaved() {
	deps := a.s.deps
	held, _, shown := a.s.held(a.kept)
	if !shown || connector.Drained(held) || deps.Tunnel.State().Running || !a.permitted() {
		return
	}
	deps.Records.Record(a.kept, request.Stopped(connector.Stop{Purpose: connector.StopRequested}, deps.Now()))
}
