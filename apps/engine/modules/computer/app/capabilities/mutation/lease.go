package mutation

import (
	"context"
	"slices"
	"strings"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// current validates under the selected owners and retains their locks through
// the callback. Only one workspace-parent mkdir, final file publication or value
// disclosure runs inside it; preparation/staging and journal IO stay outside. Exclusions bind.
func (s *engine) current(ctx context.Context, workspaceID, path string, expected *clientport.MutationDescriptor, disclose func() error) (clientport.MutationDescriptor, error) {
	if s.owner != nil {
		return s.owner.current(ctx, workspaceID, path, expected, disclose)
	}
	var descriptor clientport.MutationDescriptor
	if ctx == nil || ctx.Err() != nil {
		return descriptor, authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
	}
	calls := 0
	var inspected error
	err := s.lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: s.selected.ParticipantID,
		Inspect: func(snapshot authority.Snapshot) error {
			calls++
			reject := func(err error) error { inspected = err; return err }
			if calls != 1 {
				return reject(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"))
			}
			if snapshot.Participant == nil || snapshot.Participant.ParticipantID != s.selected.ParticipantID {
				return reject(authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store"))
			}
			if snapshot.Approval == nil {
				return reject(authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-policy"))
			}
			now := s.clock.Now()
			if now.UnixMilli() <= 0 || uint64(now.UnixMilli()) > mutation.MaxSafeInteger || !now.Before(s.deadline) {
				return reject(authority.Fail("AUTHORITY_EXPIRED", "task-grant"))
			}
			p, a := snapshot.Participant.Clone(), snapshot.Approval.Clone()
			scope, ok := authority.FindScope(p.Grant, workspaceID)
			approved, found := authority.FindApproved(a, workspaceID)
			if !ok || !found || !authority.CanonicalPath(scope.Root) || !mutation.RelativePath(path) {
				return reject(authority.Fail("AUTHORITY_PATH_DENIED", "task-grant"))
			}
			absolute := strings.TrimSuffix(scope.Root, "/") + "/" + path
			action := authority.Action{
				Identity: s.selected.Identity,
				Operation: authority.Operation{
					Kind:        authority.Write,
					WorkspaceID: workspaceID,
					Path:        absolute,
					Write:       true,
				},
			}
			if err := authority.AuthorizeComputer(p, a, action, now); err != nil {
				return reject(err)
			}
			descriptor = clientport.MutationDescriptor{
				FilePolicy:  a.FilePolicy,
				WorkspaceID: workspaceID,
				Root:        scope.Root,
				ApprovedRoot: workspace.Root{
					Path:   approved.Root,
					Device: approved.RootIdentity.Device,
					Inode:  approved.RootIdentity.Inode,
				},
			}
			depth := len(strings.Split(strings.TrimPrefix(scope.Root, "/"), "/"))
			if scope.Root == "/" {
				depth = 0
			}
			for _, ex := range append(slices.Clone(p.Grant.ExcludedPaths), a.ExcludedPaths...) {
				if ex.WorkspaceID != workspaceID || !authority.ComparableWithin(scope.Root, ex.Path) {
					continue
				}
				parts := strings.Split(strings.TrimPrefix(ex.Path, "/"), "/")
				if len(parts) > depth {
					relative := strings.Join(parts[depth:], "/")
					if !slices.Contains(descriptor.DeniedPaths, relative) {
						descriptor.DeniedPaths = append(descriptor.DeniedPaths, relative)
					}
				}
			}
			if expected != nil && !sameDescriptor(*expected, descriptor) {
				return reject(authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy"))
			}
			if ctx.Err() != nil {
				return reject(authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace"))
			}
			if disclose != nil {
				return reject(disclose())
			}
			return nil
		},
	})
	if err != nil {
		return descriptor, classify(err)
	}
	if calls != 1 {
		return descriptor, authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	return descriptor, inspected
}
