package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ContinueCommand struct{ HandleID, DispatchID, ChatHandle string }

type ContinueResult struct{ HandleID string }

// Continue selects a fresh scope for a known completed exact dispatch. This
// first startup path intentionally selects only completed tasks. The Task
// service remains responsible for capability, parent and journal-CAS admission
// at the later Continue call. Selection itself is no grant or reservation.
func (s *Selector) Continue(ctx context.Context, c ContinueCommand) (*ContinueResult, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	d := s.profile.d
	if !s.d.ValidID(c.HandleID) || !task.ID(c.DispatchID) || !s.d.ValidID(c.ChatHandle) {
		return nil, d.Classify(task.ErrInvalid)
	}
	s.d.Gate.Lock()
	record := s.turns[c.HandleID]
	if record == nil || record.selecting || record.advanced {
		s.d.Gate.Unlock()
		return nil, d.Classify(task.ErrState)
	}
	record.selecting = true
	s.d.Gate.Unlock()
	defer func() { s.d.Gate.Lock(); record.selecting = false; s.d.Gate.Unlock() }()
	input := record.turn
	chat, err := d.Chats(c.ChatHandle)
	if err != nil || !sameChatTask(record.chat, chat.Binding) {
		return nil, d.Classify(task.ErrIdentity)
	}
	if input.Scope.TaskEpoch == ^uint64(0) {
		return nil, d.Classify(task.ErrState)
	}
	if !input.Selection.Follows() {
		return nil, d.Classify(task.ErrUnsupported)
	}
	if err := input.Authority.Recheck(ctx, input.Selection.Binding()); err != nil {
		return nil, d.Classify(err)
	}
	// Damage already known is refused as Select refuses it, after the last wait
	// before the first read. Damage first met later leaves the outcome unknown.
	if d.Journal != nil && d.Journal.Unreadable() {
		return nil, d.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	before, err := record.completed(ctx, c.DispatchID)
	if err != nil {
		return nil, d.Classify(err)
	}
	id, err := s.d.NewID()
	if err != nil {
		return nil, d.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	input.Scope.TaskEpoch++
	input.Scope.TurnID, input.ChatHandle = id, c.ChatHandle
	if source, ok := input.Authority.(*Source); ok {
		// Rebind only the actual parent for this same-Chat turn. The selected
		// host/grant reader and original lazy provider client remain fixed.
		input.Authority, err = source.selectParent(ctx, c.ChatHandle)
		if err != nil {
			return nil, d.Classify(err)
		}
	}
	next, followed, err := s.publish(ctx, input, true)
	if err != nil {
		return nil, err
	}
	// Parent selection can wait. Do not expose the new scope after a concurrent
	// journal change; an unreturned address stays provisional and is retained
	// only for bounded cleanup.
	after, err := record.completed(ctx, c.DispatchID)
	if err != nil || *after != *before || s.Ready(ctx) != nil {
		return nil, d.Classify(task.ErrUnknown)
	}
	s.d.Gate.Lock()
	record.advanced, followed.provisional = true, false
	s.d.Gate.Unlock()
	return &ContinueResult{HandleID: next}, nil
}

func (r *selection) completed(ctx context.Context, dispatchID string) (*repo.Snapshot, error) {
	state, err := r.route.Read(ctx, r.turn.Scope.TaskID)
	if err != nil {
		return nil, err
	}
	if state == nil {
		return nil, task.ErrNotFound
	}
	if state.Pending != "" {
		return nil, task.ErrUnknown
	}
	b := r.turn.Scope
	expected := task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
	v := state.Task
	if v.ID != b.TaskID || v.Binding != r.turn.Selection.Binding() || v.Parent != r.turn.Parent || v.DispatchID != dispatchID || v.Admission.Binding != expected {
		return nil, task.ErrIdentity
	}
	if v.Lifecycle != task.Completed || v.Admission.State != task.AdmissionClosed || !v.Reference.Complete(task.Codex) {
		return nil, task.ErrState
	}
	return state, nil
}
