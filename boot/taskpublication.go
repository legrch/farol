package boot

import (
	"context"
	"strconv"
	"time"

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

// Current reads take only the existing negative fence and publication mutexes,
// in that order. They perform no IO, clock callback, Task/Chat reentry or wait on
// the effects lock. The Computer active bit and journal/publication revisions
// are NOT the Task selection identity. Known identical metadata may be republished
// without replacing a retained Task client; a withdrawn/unknown owner cannot.
func (s *ComputerIngress) currentCodexAuthority(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, error) {
	a, _, err := s.currentCodexPublication(ctx, hostID, scratch)
	return a, err
}

// currentCodexPublication copies both projections in ONE visit under the same
// negative fence, then binds them to this read's host and scratch. No caller
// retains the publication's selection pointer after the locks release.
func (s *ComputerIngress) currentCodexPublication(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, *wire.TaskCodexReadSelection, error) {
	if s == nil || ctx == nil || ctx.Err() != nil || !taskpublication.ValidRoute(hostID, scratch) {
		return codexclient.AuthoritySnapshot{}, nil, task.ErrUnavailable
	}
	var a codexclient.AuthoritySnapshot
	var read *wire.TaskCodexReadSelection
	err := s.withCurrent(func(held publication.Current) error {
		if held.Unknown {
			return task.ErrUnknown
		}
		p, t := held.Known, selectionOf(held.Known)
		if held.Exhausted || p == nil || t.codex == nil || p.Publication.Fence != strconv.FormatUint(held.Revision, 10) || held.Revision == 0 {
			return task.ErrUnavailable
		}
		a = *t.codex
		if t.read != nil {
			copy := *t.read
			read = &copy
		}
		return nil
	})
	if err != nil {
		return codexclient.AuthoritySnapshot{}, nil, err
	}
	return a.WithRoute(hostID, scratch), read, nil
}

// PublishedCodexTaskSource contains trusted Root-held lifetime inputs, not wire
// authority. HostID and private scratch must remain fixed for the selected host;
// actual native qualification and exclusive journal handoff are still required.
type PublishedCodexTaskSource struct {
	Current             *ComputerIngress
	HostID, ScratchRoot string
	Verifier            codexclient.SelectionVerifier
	Now                 func() time.Time
	Delivery            port.Delivery
	ChatHandle          string
	Parent              controlct.Parent
}

// BeginPublishedCodex feeds the existing current-source selector from the exact
// live publication owner. It introduces no engine, reverse RPC or disk cache.
func (s *TaskSelector) BeginPublishedCodex(ctx context.Context, input PublishedCodexTaskSource) (*wire.TaskHandle, error) {
	selector, err := s.constructed()
	if err != nil {
		return nil, err
	}
	if err := selector.Ready(ctx); err != nil {
		return nil, err
	}
	p := s.surface.profile
	if !p.publishes(input.Current) {
		return nil, taskRuntimeError(task.ErrIdentity)
	}
	read := func(ctx context.Context) (codexclient.AuthoritySnapshot, error) {
		if err := p.Available(ctx); err != nil {
			return codexclient.AuthoritySnapshot{}, err
		}
		return input.Current.currentCodexAuthority(ctx, input.HostID, input.ScratchRoot)
	}
	selected, err := read(ctx)
	if err != nil {
		return nil, taskRuntimeError(err)
	}
	return s.BeginCurrentCodex(ctx, CurrentCodexTaskSource{Authority: codexclient.SelectionAuthorityOptions{
		Selected: selected, ReadCurrent: read, Verifier: input.Verifier, Now: input.Now,
	}, Delivery: input.Delivery, ChatHandle: input.ChatHandle, Parent: input.Parent})
}
