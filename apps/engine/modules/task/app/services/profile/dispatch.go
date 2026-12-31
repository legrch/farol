package profile

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (h *Handoff) Dispatch(ctx context.Context, in capability.HandoffScope, effect capability.HandoffEffect) (task.Receipt, error) {
	s := h.profile
	if err := s.seal(ctx, &in); err != nil {
		return task.Receipt{}, err
	}
	if !in.Grant.Control {
		return task.Receipt{}, task.ErrUnsupported
	}
	if effect.OperationID == "" || effect.TaskID != in.Turn.TaskID {
		return task.Receipt{}, task.ErrInvalid
	}
	ctx = context.WithoutCancel(ctx)
	if effect.Action == task.Continue {
		in.Turn.TaskEpoch = s.epoch(in.Turn)
	}
	record, fresh, err := s.enter(in, effect.OperationID)
	if err != nil {
		return task.Receipt{}, err
	}
	receipt, reused, err := h.effect(ctx, in, record, effect)
	receipt, kept, err := s.outcome(ctx, effect.OperationID, receipt, err)
	if effect.Action == task.Cancel && reused && kept == task.Nothing {
		// The client of the running turn may be the reason, and a turn must be
		// stoppable without it. Nothing is stored, so nothing is sent twice.
		s.drop(ctx, record)
		receipt, _, err = h.effect(ctx, in, record, effect)
		receipt, kept, err = s.outcome(ctx, effect.OperationID, receipt, err)
	}
	// Only a client whose effect was settled is used again: why another one never
	// began is not known, and one that lost an answer, or was not let send, takes
	// no further effect. Nor does one that refused a stop: what it holds may be the
	// reason, and the next press must not meet it again.
	if kept != task.Settled || receipt.Code == task.NotSent || effect.Action == task.Cancel && receipt.State == task.Rejected {
		s.drop(ctx, record)
	}
	s.leave(record, in.Turn, kept == task.Nothing && (effect.Action == task.Create || effect.Action == task.Continue), fresh && effect.Action == task.Create)
	return receipt, err
}

// effect runs over the task's own client, opened now unless it has one that the
// grant still covers. Reused says that it had.
func (h *Handoff) effect(ctx context.Context, in capability.HandoffScope, record *owned, effect capability.HandoffEffect) (receipt task.Receipt, reused bool, err error) {
	s := h.profile
	s.retire(ctx, in, record)
	if effect.Action == task.Cancel && s.over(record, effect.Expected) {
		return task.Receipt{}, false, task.ErrState
	}
	turn, reused, err := h.prepareEffect(ctx, in, record)
	if err != nil {
		return task.Receipt{}, reused, err
	}
	receipt, err = turn.Apply(ctx, effect)
	return receipt, reused, err
}

func (h *Handoff) prepareEffect(ctx context.Context, in capability.HandoffScope, record *owned) (capability.HandoffTurn, bool, error) {
	s := h.profile
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	reused := record.served.active != nil
	selected := record.turns[in.Turn]
	turn, err := h.prepare(ctx, in, &record.served.active, selected.route, selected.authority, true)
	return turn, reused, err
}

// epoch is the next one for a turn that is to start. An attempt that stored
// nothing may have closed its own, so none is used twice in a run.
func (s *Service) epoch(b task.CurrentBinding) uint64 {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	next := b.TaskEpoch
	if record := s.tasks[b.TaskID]; record != nil && record.served != nil {
		next = max(next, record.served.spent+1)
		for used := range record.turns {
			next = max(next, used.TaskEpoch+1)
		}
	}
	return next
}

// enter begins the one effect a task may have in flight. That none is sent while
// the outcome of another is unknown is the journal's rule: it admits no second
// pending operation, in this run or a later one.
func (s *Service) enter(in capability.HandoffScope, operation string) (*owned, bool, error) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if s.callers[operation] == nil {
		return nil, false, task.ErrUnavailable
	}
	record, fresh, err := s.serve(in)
	if err != nil {
		return nil, false, err
	}
	if record.served.operation != "" {
		return nil, false, task.ErrUnavailable
	}
	record.served.operation, record.served.sent = operation, s.d.NewFlag()
	selected := record.turns[in.Turn]
	selected.authority = s.asking(in.Grant, in.Turn.TaskID, operation)
	record.turns[in.Turn] = selected
	return record, fresh, nil
}

// outcome tells what became of an effect, asking the journal unless the answer
// is already a known one.
func (s *Service) outcome(ctx context.Context, operation string, receipt task.Receipt, err error) (task.Receipt, task.Kept, error) {
	if err == nil && receipt.State == task.Known {
		return receipt, task.Settled, nil
	}
	op, lookup := s.d.Journal.Lookup(ctx, operation)
	var journaled *task.Journaled
	if op != nil {
		journaled = &task.Journaled{Receipt: op.Receipt, Settled: op.Settled}
	}
	return task.Outcome(err, journaled, lookup, errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled))
}

// leave ends an effect. A turn that never began is forgotten, for its route
// serves nothing more. Its task goes with it only when that was never created:
// one the journal has may be read right now over a route of the same owner.
func (s *Service) leave(record *owned, scope task.CurrentBinding, unbegun, uncreated bool) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record.served.operation, record.served.sent = "", nil
	if !unbegun {
		return
	}
	route := record.turns[scope].route
	s.routes = slices.DeleteFunc(s.routes, func(r repo.SelectedJournal) bool { return r == route })
	delete(record.turns, scope)
	record.served.spent = max(record.served.spent, scope.TaskEpoch)
	if uncreated {
		delete(s.tasks, scope.TaskID)
	}
}

// drop closes the client of a task once nothing is in flight over it.
func (s *Service) drop(ctx context.Context, record *owned) {
	s.d.Gate.Lock()
	selected := record.served.active
	record.served.active = nil
	s.d.Gate.Unlock()
	if selected != nil {
		s.part(ctx, record, selected.client)
	}
}

// part closes a client its task has given up, and keeps what it was told of an end.
func (s *Service) part(ctx context.Context, record *owned, client clientport.ProfileClient) {
	_ = s.release(ctx, client)
	if at := client.Ended(); at != (task.Reference{}) {
		s.d.Gate.Lock()
		record.served.ended = at
		s.d.Gate.Unlock()
	}
}

// over says that a client of the task, this one or one before, was told that
// exactly this turn ended.
func (s *Service) over(record *owned, turn task.Reference) bool {
	s.d.Gate.Lock()
	selected, before := record.served.active, record.served.ended
	s.d.Gate.Unlock()
	return turn != (task.Reference{}) && (before == turn || selected != nil && selected.client.Ended() == turn)
}

// retire closes, before an effect, this task's client when the grant was renewed
// since, and the idle ones of other tasks. A client with an effect in flight
// stays. One that does not close holds nothing back: only an effect in flight
// passes the write boundary.
func (s *Service) retire(ctx context.Context, in capability.HandoffScope, record *owned) {
	s.d.Gate.Lock()
	idle := map[*owned]clientport.ProfileClient{}
	for _, other := range s.tasks {
		if other.served == nil || other.served.active == nil {
			continue
		}
		if other == record && !other.served.active.matches(in) || other != record && other.served.operation == "" {
			idle[other] = other.served.active.client
			other.served.active = nil
		}
	}
	s.d.Gate.Unlock()
	for other, client := range idle {
		s.part(ctx, other, client)
	}
}

// recheckDispatch is the client's immutable hook at its physical write boundary.
// It checks the same durable pending operation, current Task route and actual
// parent after provider waits; reads grant no fresh admission. A task that no
// Chat turn started has the caller of its one operation in place of a parent.
func (s *Service) recheckDispatch(ctx context.Context, intent task.Intent, selectedClient *bound) error {
	if err := s.available(ctx); err != nil {
		return err
	}
	a := intent.Admission
	scope := task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}
	s.d.Gate.Lock()
	record := s.tasks[intent.TaskID]
	if record == nil || record.selection.Binding() != intent.Binding || record.parent != intent.Parent || !a.Valid() || a.TaskID != intent.TaskID || !record.dispatches(intent, selectedClient, scope) {
		s.d.Gate.Unlock()
		return task.ErrIdentity
	}
	selected, ok := record.turns[scope]
	var sent clientport.ProfileFlag
	if record.served != nil && record.served.operation == intent.OperationID {
		sent = record.served.sent
	}
	s.d.Gate.Unlock()
	if !ok {
		return task.ErrIdentity
	}
	operation, err := selected.route.Lookup(ctx, intent.OperationID)
	if err != nil {
		return err
	}
	if operation == nil || operation.Settled || operation.Intent != intent {
		return task.ErrUnknown
	}
	if intent.Action == task.Message || intent.Action == task.Cancel {
		// Steer and stop control the existing running dispatch, never a newly
		// selected turn. A matching pending intent alone cannot refresh its active
		// target. Admitting a stop has already revoked the turn's admission.
		state := task.AdmissionActive
		if intent.Action == task.Cancel {
			state = task.AdmissionRevoked
		}
		snapshot, readErr := selected.route.Read(ctx, intent.TaskID)
		if readErr != nil {
			return readErr
		}
		if snapshot == nil || snapshot.Pending != intent.OperationID || snapshot.Task.ID != intent.TaskID || snapshot.Task.Binding != intent.Binding || snapshot.Task.Parent != intent.Parent || snapshot.Task.Reference != intent.Expected || !intent.Expected.Complete(task.Codex) || snapshot.Task.Lifecycle != task.Running || snapshot.Task.CancelRequested || snapshot.Task.Admission.Binding != a || snapshot.Task.Admission.State != state || (intent.ExactDispatchID != "" && snapshot.Task.DispatchID != intent.ExactDispatchID) {
			return task.ErrState
		}
	}
	if err = selected.authority.Recheck(ctx, intent.Binding); err != nil {
		return err
	}
	if intent.Action != task.Cancel {
		err = selected.route.WithCurrent(ctx, func(current *task.CurrentBinding) error {
			if current == nil || *current != scope {
				return task.ErrState
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	// Complete Task-owner waiting before the final actual Chat parent read.
	// No journal/host work or lifetime gate acquisition follows that read.
	if err = selected.authority.RecheckParent(ctx, intent.Parent); err != nil {
		return err
	}
	if err = s.available(ctx); err != nil {
		return err
	}
	// The parent read may have waited, so the route is asked again, from memory,
	// with nothing left to wait for before the write. The pending intention is
	// already durable: a refusal here leaves the outcome unknown.
	if err = selected.route.Sendable(intent.Action); err != nil {
		return err
	}
	if sent != nil {
		sent.Store(true)
	}
	return nil
}

// dispatches says which actions the record's client may write. A Chat task is
// never stopped here; a handoff writes only the operation it is running. The
// caller holds the gate.
func (o *owned) dispatches(intent task.Intent, selected *bound, scope task.CurrentBinding) bool {
	if o.served == nil && selected != nil {
		return false
	}
	if o.served != nil {
		if selected == nil || selected != o.served.active || selected.scope != scope || o.served.operation != intent.OperationID {
			return false
		}
	}
	switch intent.Action {
	case task.Create, task.Continue, task.Message:
		return true
	case task.Cancel:
		return o.served != nil
	}
	return false
}
