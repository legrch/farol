package boot

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/task/app/port"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

// publishedGrant copies what a Task source is joined with out of the approval
// of the same publication.
func publishedGrant(approval authority.Approval) port.TaskGrant {
	grant := port.TaskGrant{Generation: approval.Generation, ExpiresAt: approval.ExpiresAt}
	for _, w := range approval.Workspaces {
		git := ""
		if w.GitMetadata != nil {
			git = w.GitMetadata.CommonDirectory
		}
		grant.Workspaces = append(grant.Workspaces, port.TaskGrantWorkspace{WorkspaceID: w.WorkspaceID, Root: w.Root, Access: string(w.Access), GitCommonDirectory: git, HistoryApproved: w.GitHistoryApproved})
	}
	for _, x := range approval.ExcludedPaths {
		grant.Excluded = append(grant.Excluded, x.WorkspaceID)
	}
	return grant
}

// currentCodexPublication copies both projections in ONE visit under the same
// negative fence, then binds them to this read's host and scratch. The visit
// takes only the existing fence and publication mutexes, in that order, and
// performs no IO, clock callback, Task/Chat reentry or wait on the effects lock.
// Known identical metadata may be republished without replacing a retained Task
// client; a withdrawn or unknown owner cannot. No caller retains the
// publication's selection pointer after the locks release.
func (s *ComputerIngress) currentCodexPublication(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, *wire.TaskCodexReadSelection, error) {
	if s == nil {
		return codexclient.AuthoritySnapshot{}, nil, task.ErrUnavailable
	}
	if err := taskpublication.Requested(ctx, hostID, scratch); err != nil {
		return codexclient.AuthoritySnapshot{}, nil, err
	}
	var a codexclient.AuthoritySnapshot
	var read *wire.TaskCodexReadSelection
	err := s.withCurrent(func(held publication.Current) error {
		t := selectionOf(held.Known)
		visit := taskpublication.Visit{Unknown: held.Unknown, Exhausted: held.Exhausted, Selected: t.codex != nil, Revision: held.Revision}
		if held.Known != nil {
			visit.Published, visit.Fence = true, held.Known.Publication.Fence
		}
		if err := taskpublication.Readable(visit); err != nil {
			return err
		}
		a = *t.codex
		read = taskpublication.Copy(t.read)
		return nil
	})
	if err != nil {
		return codexclient.AuthoritySnapshot{}, nil, err
	}
	return a.WithRoute(hostID, scratch), read, nil
}

// currentCodexReadAuthority returns only the exact pair in the same guarded
// publication as the snapshot. This metadata does not prove native/provider
// membership or authority and activates no external read route.
func (s *ComputerIngress) currentCodexReadAuthority(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, controlct.Reference, error) {
	a, read, err := s.currentCodexPublication(ctx, hostID, scratch)
	if err != nil {
		return codexclient.AuthoritySnapshot{}, controlct.Reference{}, err
	}
	ref, err := taskpublication.Reference(read)
	if err != nil {
		return codexclient.AuthoritySnapshot{}, controlct.Reference{}, err
	}
	return a, ref, nil
}
