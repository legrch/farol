package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// enter asks the caller, then reads the live grant. Nothing is read for a caller
// that may not see.
func (s *Service) enter(ctx context.Context, caller capability.HandoffCaller) (*capability.HandoffGrant, error) {
	if err := asked(ctx, caller); err != nil {
		return nil, err
	}
	grant, err := s.granted(ctx)
	if err != nil {
		return nil, err
	}
	control, err := s.checkProject(ctx, grant)
	// The saved route is the only folder here, so one that may not be read is
	// no handoff at all.
	if errors.Is(err, task.ErrAgentWorkspace) {
		err = task.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	// A reader without a usable shell may only consult the saved journal.
	current := *grant
	current.Control = grant.Control && control
	return &current, nil
}

func (s *Service) checkProject(ctx context.Context, g *capability.HandoffGrant) (bool, error) {
	if s.project == nil {
		return false, task.ErrUnavailable
	}
	b := g.Selection.Binding()
	project := publication.AgentProject{
		OwnerID: g.Origin.OwnerID, Generation: g.ComputerGeneration, WorkspaceID: b.WorkspaceID,
		Root: b.Writer.Path, GitCommonDirectory: b.Writer.GitCommonDirectory, Sandbox: g.Sandbox,
	}
	if b.Project.GitCommonDirectory != project.GitCommonDirectory {
		return false, task.ErrUnavailable
	}
	return s.project(ctx, project)
}

// asked asks the caller. Nothing is read for one that may not ask.
func asked(ctx context.Context, caller capability.HandoffCaller) error {
	if caller == nil {
		return task.ErrUnavailable
	}
	return caller(ctx)
}

// granted reads the live grant of the saved route.
func (s *Service) granted(ctx context.Context) (*capability.HandoffGrant, error) {
	grant, err := s.d.Grants.Current(ctx)
	if err != nil || !s.live(grant) {
		return nil, task.ErrUnavailable
	}
	return grant, nil
}

// live reports a whole grant of this lifetime that may see and has not expired.
func (s *Service) live(grant *capability.HandoffGrant) bool {
	return grant != nil && grant.Selection != nil && grant.Authority != nil && grant.Origin == s.d.Origin && grant.See && s.d.Clock.Now().Before(grant.ExpiresAt)
}

// Stored rows need the same publication, participant and physical folder.
// They carry no authority to open a provider connection.
func (s *Service) discloseJournal(ctx context.Context, caller capability.HandoffCaller, grant *capability.HandoffGrant) error {
	reader := *grant
	reader.Control = false
	return s.disclose(ctx, caller, &reader)
}

// disclose rechecks the publication and the live slot after the read.
func (s *Service) disclose(ctx context.Context, caller capability.HandoffCaller, grant *capability.HandoffGrant) error {
	recheck := grant.Authority.Recheck
	if !grant.Control {
		recheck = grant.RecheckJournal
		if recheck == nil {
			return task.ErrUnavailable
		}
	}
	if err := recheck(ctx, grant.Selection.Binding()); err != nil {
		return err
	}
	control, err := s.checkProject(ctx, grant)
	if err != nil || grant.Control && !control {
		return task.ErrUnavailable
	}
	if !s.d.Clock.Now().Before(grant.ExpiresAt) {
		return task.ErrUnavailable
	}
	return caller(ctx)
}

// scope rebuilds the turn of a stored admission, in this run or an earlier one.
func scope(grant *capability.HandoffGrant, a task.AdmissionBinding) capability.HandoffScope {
	return capability.HandoffScope{Grant: grant, Turn: task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}}
}
