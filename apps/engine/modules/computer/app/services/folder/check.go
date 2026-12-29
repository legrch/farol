package folder

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// CheckCommand checks access to one approved folder. CheckID correlates the
// check with its saved witness and may be empty.
type CheckCommand struct {
	WorkspaceID, CheckID string
	// Generation pins a guide check to the approval it was planned over.
	Generation *uint64
}

// CheckResult is its answer.
type CheckResult struct{ Outcome }

// Check inspects an already approved folder and records what it found. It
// returns no name from the folder and changes no selection.
func (s *Service) Check(ctx context.Context, command CheckCommand) (*CheckResult, error) {
	refuse := func(code string) (*CheckResult, error) { return &CheckResult{refused(code)}, nil }
	state, shown := s.state(ctx)
	if !shown {
		return refuse(rules.CodeUnavailable)
	}
	generation := state.Computer.Generation
	if command.Generation != nil && *command.Generation != generation {
		return refuse(rules.CodeRootChanged)
	}
	w := find(state, command.WorkspaceID)
	if w == nil {
		return refuse(rules.CodeNotFound)
	}
	if w.RootIdentity == nil {
		return refuse(rules.CodeUnverified)
	}
	code, writable := rules.CodeNotFound, false
	// The measurement and the inspection share one bound.
	waiting, stop := s.readBound(ctx)
	defer stop()
	switch measured, err := s.identity(ctx, waiting, w.Root); {
	case err == nil:
		seen, found, lost, skipped := s.inspect(ctx, waiting, generation, *w, measured)
		if skipped {
			return refuse(found)
		}
		if lost {
			return &CheckResult{unknown(rules.Reads.Code(found))}, nil
		}
		// The folder was not read, so its last check stands, as in Verify.
		if rules.Unapproved(found) {
			return refuse(rules.Reads.Code(found))
		}
		code, writable = found, seen.WritableByOthers
	// Not measured is not gone: a recorded refusal would withdraw the evidence.
	case !errors.Is(err, repo.RootGone):
		return refuse(rules.CodeReadFailed)
	}
	if command.CheckID != "" && !rules.Identifier(command.CheckID) || !rules.Digest(s.deps.BuildID) || !rules.Measured(*w.RootIdentity) {
		return refuse(rules.CodeInput)
	}
	kept, cancel := s.kept(ctx)
	defer cancel()
	recorded := s.deps.Records.Check(kept, settings.CheckCommand{
		WorkspaceID: w.WorkspaceID, ExpectedGeneration: generation, BuildID: s.deps.BuildID, CheckID: command.CheckID,
		RootIdentity: *w.RootIdentity, Success: code == "", WritableByOthers: writable, At: moment(s.deps.Now()),
	})
	// A save with a code says what of it could not be recorded, which the owner
	// is told over the folder's own refusal.
	if recorded.Status != Done || recorded.Code != "" {
		return &CheckResult{passed(recorded)}, nil
	}
	if code != "" {
		return &CheckResult{Outcome{Status: Done, Code: rules.Reads.Code(code)}}, nil
	}
	return &CheckResult{done()}, nil
}

// find is the saved folder of an ID, nil where there is none.
func find(state settings.State, workspaceID string) *snapshot.Workspace {
	at := slices.IndexFunc(state.Computer.Workspaces, func(w snapshot.Workspace) bool { return w.WorkspaceID == workspaceID })
	if at < 0 {
		return nil
	}
	return &state.Computer.Workspaces[at]
}

// inspect reads an approved folder within the bound, under the generation it was
// asked at and against a measurement of this attempt, never the saved pair. The
// code is empty where the folder stands. lost says the read may not have reached
// its end: it may have written a renewal of the approval, so the command that
// asked is unknown and records and withdraws nothing. skipped says it was not
// begun, so nothing was read or written.
func (s *Service) inspect(ctx, bound context.Context, generation uint64, w snapshot.Workspace,
	measured authority.RootIdentity) (seen capability.FolderInspection, code string, lost, skipped bool) {
	scope := capability.FolderScope{Generation: generation, WorkspaceID: w.WorkspaceID, RelativePath: "."}
	found, err := within(ctx, bound, s, w.Root, func(ctx context.Context) (*capability.FolderInspection, error) {
		return s.deps.Browser.Inspect(ctx, scope)
	})
	switch {
	case errors.Is(err, errNotRead):
		return seen, rules.CodeReadFailed, false, true
	case err != nil:
		var failure *rules.Failure
		return seen, cause(err), !errors.As(err, &failure) || failure.Unknown, false
	}
	current, shown := s.state(ctx)
	if found == nil || found.Root != (capability.FolderRoot{Path: w.Root, Device: measured.Device, Inode: measured.Inode}) ||
		!shown || current.Computer.Generation != generation {
		return seen, rules.CodeRootChanged, false, false
	}
	return *found, "", false, false
}
