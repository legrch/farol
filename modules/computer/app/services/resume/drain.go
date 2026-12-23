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
	// drainUnsaved: the connector stopped and the record was not saved.
	drainUnsaved
)

// busy reports that something is running or pending over this document.
func (s *Service) busy(held *document.Object) bool {
	state, facts := s.deps.Connector.State(), s.deps.Desktop.Facts()
	quiet := connector.Work{
		PendingEdit: held.Get("computer.pendingEdit") != nil,
		Slot:        s.deps.Slot.Held(), Authority: s.deps.Authority.Held(),
		Editing: facts.Editing, Agent: facts.Agent, Task: facts.Task,
		Starting: state.Starting, Running: state.Running,
	}.Quiet()
	s.mu.lock()
	defer s.mu.unlock()
	return !quiet || s.stopping > 0
}

// drain stops a running connector and saves that it is owed back; so is a saved
// ready one that is not running.
func (s *Service) drain() drain {
	state := s.deps.Connector.State()
	held := s.current()
	ready := held != nil && held.Text("connectors.secureMcp.runtime.state") == string(connector.RuntimeReady)
	if !state.Running && !ready {
		return drainDone
	}
	// An owner's Stop waits until the holds are given back again, so the part is
	// opened before them and ended after them.
	s.mu.lock()
	if s.closed || s.stopping > 0 {
		s.mu.unlock()
		return drainBusy
	}
	end := s.begin(func() {})
	s.mu.unlock()
	defer end()
	authority, ok := s.deps.Authority.Hold()
	if !ok {
		return drainBusy
	}
	defer authority()
	slot, ok := s.deps.Slot.Hold()
	if !ok {
		return drainBusy
	}
	defer slot()
	// A process that is gone with an effect still open was not confirmed
	// stopped.
	if !state.Running && s.deps.Connector.State().Unresolved {
		return drainUnconfirmed
	}
	// Neither Close nor the owner's Stop interrupts a stop or its record.
	kept := context.WithoutCancel(s.ctx)
	if state.Running {
		if s.deps.Connector.Stop(kept) != nil {
			return drainUnconfirmed
		}
		s.restoring()
	}
	if s.deps.Records.RecordDrained(kept).Status != capability.RecordDone {
		return drainUnsaved
	}
	return drainDone
}

// restoring notes that a confirmed stop of a running connector was Farol's, so
// that this session owes it back.
func (s *Service) restoring() {
	if s.mark != nil {
		s.mark.Restore = true
	}
}
