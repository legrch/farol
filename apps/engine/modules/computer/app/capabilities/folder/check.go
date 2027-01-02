package folder

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Check inspects an already approved folder and records what it found. It
// returns no name from the folder and changes no selection.
func (s *Capability) Check(ctx context.Context, command capabilityport.FolderCheckCommand) (*capabilityport.FolderCheckResult, error) {
	refuse := func(code string) (*capabilityport.FolderCheckResult, error) {
		return &capabilityport.FolderCheckResult{Outcome: connector.Declined(code)}, nil
	}
	state, shown := s.state(ctx)
	if !shown {
		return refuse(folder.CodeUnavailable)
	}
	generation := state.Computer.Generation
	if command.Generation != nil && *command.Generation != generation {
		return refuse(folder.CodeRootChanged)
	}
	w := state.Folder(command.WorkspaceID)
	if w == nil {
		return refuse(folder.CodeNotFound)
	}
	evidence := state.Evidence(w)
	if evidence == nil {
		return refuse(folder.CodeUnverified)
	}
	code, writable := folder.CodeNotFound, false
	// Both measurements and the inspection share one bound.
	waiting, stop := s.readBound(ctx)
	defer stop()
	switch measured, err := s.identity(ctx, waiting, w.Root); {
	case err == nil:
		seen, found, lost, failed := s.inspect(ctx, waiting, generation, *w, measured)
		if failed != nil {
			return refuse(folder.CodeReadFailed)
		}
		if lost {
			return &capabilityport.FolderCheckResult{Outcome: connector.Uncertain(folder.Reads.Code(found))}, nil
		}
		// The folder was not read, so its last check stands, as in Verify.
		if folder.Unapproved(found) {
			return refuse(folder.Reads.Code(found))
		}
		code, writable = found, seen.WritableByOthers
	// Not measured is not gone: a recorded refusal would withdraw the evidence.
	case !errors.Is(err, repoport.RootGone):
		return refuse(folder.CodeReadFailed)
	}
	if !folder.ValidCheck(command.CheckID, s.deps.BuildID, *w.RootIdentity) {
		return refuse(folder.CodeInput)
	}
	kept, cancel := s.kept(ctx)
	defer cancel()
	recorded := s.deps.Records.Record(kept, request.Checked(settings.CheckCommand{
		WorkspaceID:        w.WorkspaceID,
		Expected:           evidence,
		ExpectedGeneration: generation,
		BuildID:            s.deps.BuildID,
		CheckID:            command.CheckID,
		RootIdentity:       *w.RootIdentity,
		Success:            code == "",
		WritableByOthers:   writable,
		At:                 settings.Moment(s.deps.Now()),
	}))
	// A save with a code says what of it could not be recorded, which the owner
	// is told over the folder's own refusal.
	if recorded.Status != connector.RecordDone || recorded.Code != "" {
		return &capabilityport.FolderCheckResult{Outcome: recorded.Outcome()}, nil
	}
	if code != "" {
		return &capabilityport.FolderCheckResult{Outcome: connector.Outcome{
			Status: connector.RecordDone,
			Code:   folder.Reads.Code(code),
		}}, nil
	}
	return &capabilityport.FolderCheckResult{Outcome: connector.Succeeded()}, nil
}

// inspect checks that the same directory stood at the path on both sides
// of one inspection. A lost inspection may have renewed the approval. A read
// that could not start or a failed measurement gives no evidence to save.
func (s *Capability) inspect(ctx, bound context.Context, generation uint64, w snapshot.Workspace,
	measured authority.RootIdentity) (seen capabilityport.FolderInspection, code string, lost bool, failed error) {
	scope := capabilityport.FolderScope{
		Generation:   generation,
		WorkspaceID:  w.WorkspaceID,
		RelativePath: ".",
	}
	found, err := within(ctx, bound, s, w.Root, func(ctx context.Context) (*capabilityport.FolderInspection, error) {
		return s.deps.Browser.Inspect(ctx, scope)
	})
	switch {
	case errors.Is(err, errNotRead):
		return seen, "", false, err
	case err != nil:
		var failure *domain.FolderFailure
		return seen, folder.Cause(err), !errors.As(err, &failure) || failure.Unknown, nil
	}
	current, shown := s.state(ctx)
	if found == nil || found.Root != (workspace.Root{
		Path:   w.Root,
		Device: measured.Device,
		Inode:  measured.Inode,
	}) ||
		!shown || current.Computer.Generation != generation {
		return seen, folder.CodeRootChanged, false, nil
	}
	switch after, err := s.identity(ctx, bound, w.Root); {
	case errors.Is(err, repoport.RootGone) || err == nil && after != measured:
		return seen, folder.CodeRootChanged, false, nil
	case err != nil:
		return seen, "", false, err
	}
	return *found, "", false, nil
}
