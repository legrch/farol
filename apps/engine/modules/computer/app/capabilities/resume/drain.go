package resume

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// When Farol may stop the connector for work of its own, and that stop: nothing
// of the profile running, the confirmed stop under both holds, and the drained
// runtime saved as owed back.

// drain is what became of one quiet drain.
type drain uint8

const (
	drainDone drain = iota + 1
	// drainBusy: nothing was stopped.
	drainBusy
	// drainUnconfirmed: the end of the stop is unknown; nothing was recorded.
	drainUnconfirmed
	// drainUnsaved: the connector stopped and the record was refused.
	drainUnsaved
	// drainUnknown: the connector stopped and the record may be saved.
	drainUnknown
)

// work is what runs or is pending over this document, the holds aside.
func work(held *document.Object, state connector.Process, facts host.Facts) connector.Work {
	return connector.Work{
		PendingEdit: held.Get("computer.pendingEdit") != nil,
		Editing:     facts.Editing, Task: facts.Task,
		Starting: state.Starting, Running: state.Running,
	}
}

// busy is the look before a drain: something is running or pending over this
// document, or a hold is taken.
func (s *Capability) busy(held *document.Object) bool {
	now := work(held, s.deps.Connector.State(), s.deps.Desktop.Facts())
	now.Slot, now.Authority = s.deps.Slot.Busy(), s.deps.Authority.Held(context.Background())
	s.mu.lock()
	defer s.mu.unlock()
	return !now.Quiet() || s.stopping > 0
}

// drain stops a running connector and saves that it is owed back; so is a saved
// ready one that is not running. decided is the document the caller's checks
// were made over, and returns says that a running connector may be stopped for
// them. Where it is done it answers the document it leaves: decided, or the one
// its record published.
func (s *Capability) drain(decided *document.Object, returns bool) (drain, *document.Object) {
	ready := func(held *document.Object) bool {
		return held.Text("connectors.secureMcp.runtime.state") == string(connector.RuntimeReady)
	}
	// One look before the holds: nothing to stop takes none, and a connector
	// that may not be stopped is left alone.
	state, held := s.deps.Connector.State(), s.present(decided)
	switch {
	case held == nil || state.Running && !returns:
		return drainBusy, nil
	case !state.Running && !state.Unresolved && !ready(held):
		return drainDone, held
	}
	// An owner's Stop waits until the holds are given back again, so the part is
	// opened before them and ended after them.
	s.mu.lock()
	if s.closed || s.stopping > 0 {
		s.mu.unlock()
		return drainBusy, nil
	}
	end := s.begin(func() {})
	s.mu.unlock()
	defer end()
	authority, ok := s.deps.Authority.HoldStart(context.Background())
	if !ok {
		return drainBusy, nil
	}
	defer authority()
	slot, ok := s.deps.Slot.Claim()
	if !ok {
		return drainBusy, nil
	}
	defer slot()
	// Everything is decided on what is read under the holds: a start may have
	// finished, work begun or the settings moved since any look before them.
	state, held = s.deps.Connector.State(), s.present(decided)
	// Before a Stop the desktop's admissions are not only read: the quiet is
	// taken, so that nothing begins until the stop and its record have ended.
	facts, quiet := host.Facts{}, true
	if state.Running {
		release, taken := s.deps.Desktop.Quiet()
		if quiet = taken; taken {
			defer release()
		}
	} else {
		facts = s.deps.Desktop.Facts()
	}
	s.mu.lock()
	overtaken := s.closed || s.stopping > 0
	s.mu.unlock()
	switch {
	case overtaken || !quiet || facts.Closed || held == nil || !work(held, state, facts).Quiet() || state.Running && !returns:
		return drainBusy, nil
	// An effect without a confirmed end: nothing says that the connector stopped.
	case state.Unresolved:
		return drainUnconfirmed, nil
	case !state.Running && !ready(held):
		return drainDone, held
	}
	// Neither Close nor the owner's Stop interrupts a stop or its record.
	kept := context.WithoutCancel(s.ctx)
	if state.Running {
		answer := s.deps.Connector.Drain(kept)
		switch {
		// Nothing was sent: the connector runs as before.
		case answer.Status == connector.RecordRefused:
			return drainBusy, nil
		case !succeeded(answer.Status, answer.Code):
			return drainUnconfirmed, nil
		}
		s.restoring()
	}
	// A confirmed stop Farol made itself: the runtime stays saved, unreachable and
	// owed back.
	recorded := s.deps.Records.Record(kept,
		request.Stopped(connector.Stop{Purpose: connector.StopForVerification}, s.deps.Now()))
	switch recorded.Status {
	case connector.RecordDone:
		return drainDone, recorded.Document
	case connector.RecordRefused:
		return drainUnsaved, nil
	}
	return drainUnknown, nil
}

// restoring notes that a confirmed stop of a running connector was Farol's, so
// that this session owes it back.
func (s *Capability) restoring() {
	if s.mark != nil {
		s.mark.Restore = true
	}
}
