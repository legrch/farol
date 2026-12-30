package profile

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// asking joins the grant to the caller of an operation: both are asked where a
// Chat task asks its authority, the caller alone where it asks its parent. A
// read names no operation; whoever asks for it checks the caller around it.
func (s *Service) asking(grant *capability.HandoffGrant, taskID, operation string) authority {
	return authority{profile: s, delegate: granted{s, grant, taskID, operation}, parent: participant{s, operation}}
}

type granted struct {
	profile           *Service
	grant             *capability.HandoffGrant
	taskID, operation string
}

var _ peerport.Authority = granted{}

func (g granted) Resolve(ctx context.Context, selection task.Selection) (task.Binding, error) {
	return g.grant.Authority.Resolve(ctx, selection)
}

// Recheck asks the caller too while the operation has a write to come. What was
// sent is recorded whether or not the caller may still send: a known start must
// stay known, and every further write asks the caller again as its parent. The
// turn it started reports events long after, and they need only the grant: there
// is nobody left to ask, and the write boundary refuses an operation that ended.
func (g granted) Recheck(ctx context.Context, binding task.Binding) error {
	if current := g.grant.Selection.Binding(); g.operation == "" && current.Same(binding) {
		binding = current // A read of a task from before the volume was renumbered.
	}
	if err := g.grant.Authority.Recheck(ctx, binding); err != nil {
		return err
	}
	if !g.profile.unsent(g.taskID, g.operation) {
		return nil
	}
	return g.profile.asked(ctx, g.operation)
}

func (g granted) RecheckParent(_ context.Context, parent task.Parent) error {
	if parent != (task.Parent{}) {
		return task.ErrIdentity
	}
	return nil
}

type participant struct {
	profile   *Service
	operation string
}

func (p participant) RecheckParent(ctx context.Context, _ task.Parent) error {
	return p.profile.asked(ctx, p.operation)
}

// unsent says the operation is the one the task is running and nothing of it has
// passed the write boundary yet.
func (s *Service) unsent(taskID, operation string) bool {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record := s.tasks[taskID]
	return operation != "" && record != nil && record.served != nil && record.served.operation == operation && !record.served.sent.Load()
}

// asked asks the caller of an operation. One that is no longer claimed has
// nobody to ask, and is refused.
func (s *Service) asked(ctx context.Context, operation string) error {
	if operation == "" {
		return nil
	}
	s.d.Gate.Lock()
	caller := s.callers[operation]
	s.d.Gate.Unlock()
	if caller == nil {
		return task.ErrUnavailable
	}
	return caller(ctx)
}
