package start

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// HaltCommand stops the running connector for a change of authority. Parent
// identifies the original stop whose admission must run under the halt lock.
type HaltCommand struct{ Parent string }

// HaltResult is its answer. Revision is that of the Stop this halt began, which
// the confirmation it asks for must carry.
type HaltResult struct {
	Confirmed bool
	Revision  connector.StartRevision
	Closure   connector.Closure
}

// Halt runs that halt. Once begun it runs to its end.
func (h authorityHalt) Halt(ctx context.Context, command HaltCommand) (*HaltResult, error) {
	s := h.s
	kept := context.WithoutCancel(ctx)
	result := &HaltResult{}
	if (command.Parent == "") != (h.admit == nil) || !s.deps.Slot.Claimed() || !s.deps.Reservation.Stands(kept) {
		return result, nil
	}
	s.turn.lock()
	defer s.turn.unlock()
	closure, end := s.ordered(kept, order{ended: connector.EndedByChange, parent: command.Parent, admit: h.admit}, &result.Revision)
	result.Closure, result.Confirmed = closure, end == haltConfirmed
	return result, nil
}

// forHalt binds the journal admission to one halt. The caller holds the
// reservation and the slot. An ordinary halt has no admission.
func (s *Service) forHalt(admit func(context.Context) bool) halter {
	return authorityHalt{s: s, admit: admit}
}

type authorityHalt struct {
	s     *Service
	admit func(context.Context) bool
}
