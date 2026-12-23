package resume

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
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
func work(held *document.Object, state capability.ResumeState, facts capability.ResumeFacts) connector.Work {
	return connector.Work{
		PendingEdit: held.Get("computer.pendingEdit") != nil,
		Editing:     facts.Editing, Agent: facts.Agent, Task: facts.Task,
		Starting: state.Starting, Running: state.Running,
	}
}

// busy is the look before a drain: something is running or pending over this
// document, or a hold is taken.
func (s *Service) busy(held *document.Object) bool {
	now := work(held, s.deps.Connector.State(), s.deps.Desktop.Facts())
	now.Slot, now.Authority = s.deps.Slot.Held(), s.deps.Authority.Held()
	s.mu.lock()
	defer s.mu.unlock()
	return !now.Quiet() || s.stopping > 0
}

// present is the document while it is still the one the caller decided on, nil
// otherwise.
func (s *Service) present(decided *document.Object) *document.Object {
	if held := s.current(); held != nil && held.Count("revision") == decided.Count("revision") {
		return held
	}
	return nil
}

// drain stops a running connector and saves that it is owed back; so is a saved
// ready one that is not running. decided is the document the caller's checks
// were made over, and returns says that a running connector may be stopped for
// them. Where it is done it answers the document it leaves: decided, or the one
// its record published.
func (s *Service) drain(decided *document.Object, returns bool) (drain, *document.Object) {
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
	authority, ok := s.deps.Authority.Hold()
	if !ok {
		return drainBusy, nil
	}
	defer authority()
	slot, ok := s.deps.Slot.Hold()
	if !ok {
		return drainBusy, nil
	}
	defer slot()
	// Everything is decided on what is read under the holds: a start may have
	// finished, work begun or the settings moved since any look before them.
	state, held = s.deps.Connector.State(), s.present(decided)
	// Before a Stop the desktop's admissions are not only read: the quiet is
	// taken, so that nothing begins until the stop and its record have ended.
	facts, quiet := capability.ResumeFacts{}, true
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
		ended := s.deps.Log.Begin(kept, capability.ConnectorOperation{Kind: capability.LogStop, Source: capability.LogOwner})
		answer := s.deps.Connector.Stop(kept)
		ended(kept, stopEnd(answer))
		switch {
		// Nothing was sent: the connector runs as before.
		case answer.Status == capability.RecordRefused:
			return drainBusy, nil
		case !succeeded(answer):
			return drainUnconfirmed, nil
		}
		s.restoring()
	}
	recorded := s.deps.Records.RecordDrained(kept)
	switch recorded.Status {
	case capability.RecordDone:
		return drainDone, recorded.Document
	case capability.RecordRefused:
		return drainUnsaved, nil
	}
	return drainUnknown, nil
}

// stopEnd is a drain's stop as the operations log says it. A stop whose end is
// not known is never told as one of a known end.
func stopEnd(answer capability.ResumeAnswer) capability.ConnectorEnd {
	if succeeded(answer) {
		return capability.ConnectorEnd{}
	}
	if answer.Status == capability.RecordRefused {
		return capability.ConnectorEnd{Code: answer.Code}
	}
	code := answer.Code
	if code == "" {
		code = "CONNECTOR_STOP_UNCONFIRMED"
	}
	return capability.ConnectorEnd{Code: code, Lost: true}
}

// restoring notes that a confirmed stop of a running connector was Farol's, so
// that this session owes it back.
func (s *Service) restoring() {
	if s.mark != nil {
		s.mark.Restore = true
	}
}
