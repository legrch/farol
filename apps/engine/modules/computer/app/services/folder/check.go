package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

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
type CheckResult struct{ connector.Outcome }

// Check inspects an already approved folder and records what it found. It
// returns no name from the folder and changes no selection.
func (s *Service) Check(ctx context.Context, command CheckCommand) (*CheckResult, error) {
	refuse := func(code string) (*CheckResult, error) { return &CheckResult{connector.Declined(code)}, nil }
	state, shown := s.state(ctx)
	if !shown {
		return refuse(rules.CodeUnavailable)
	}
	generation := state.Computer.Generation
	if command.Generation != nil && *command.Generation != generation {
		return refuse(rules.CodeRootChanged)
	}
	w := state.Folder(command.WorkspaceID)
	if w == nil {
		return refuse(rules.CodeNotFound)
	}
	evidence := state.Evidence(w)
	if evidence == nil {
		return refuse(rules.CodeUnverified)
	}
	code, writable := rules.CodeNotFound, false
	// Both measurements and the inspection share one bound.
	waiting, stop := s.readBound(ctx)
	defer stop()
	switch measured, err := s.identity(ctx, waiting, w.Root); {
	case err == nil:
		seen, found, lost, failed := s.inspect(ctx, waiting, generation, *w, measured)
		if failed != nil {
			return refuse(rules.CodeReadFailed)
		}
		if lost {
			return &CheckResult{connector.Uncertain(rules.Reads.Code(found))}, nil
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
	if !rules.ValidCheck(command.CheckID, s.deps.BuildID, *w.RootIdentity) {
		return refuse(rules.CodeInput)
	}
	kept, cancel := s.kept(ctx)
	defer cancel()
	recorded := s.deps.Records.Check(kept, settings.CheckCommand{
		WorkspaceID: w.WorkspaceID, Expected: evidence, ExpectedGeneration: generation, BuildID: s.deps.BuildID, CheckID: command.CheckID,
		RootIdentity: *w.RootIdentity, Success: code == "", WritableByOthers: writable, At: settings.Moment(s.deps.Now()),
	})
	// A save with a code says what of it could not be recorded, which the owner
	// is told over the folder's own refusal.
	if recorded.Status != connector.RecordDone || recorded.Code != "" {
		return &CheckResult{recorded.Outcome()}, nil
	}
	if code != "" {
		return &CheckResult{connector.Outcome{Status: connector.RecordDone, Code: rules.Reads.Code(code)}}, nil
	}
	return &CheckResult{connector.Succeeded()}, nil
}

// inspect checks that the same directory stood at the path on both sides
// of one inspection. A lost inspection may have renewed the approval. A read
// that could not start or a failed measurement gives no evidence to save.
func (s *Service) inspect(ctx, bound context.Context, generation uint64, w snapshot.Workspace,
	measured authority.RootIdentity) (seen capability.FolderInspection, code string, lost bool, failed error) {
	scope := capability.FolderScope{Generation: generation, WorkspaceID: w.WorkspaceID, RelativePath: "."}
	found, err := within(ctx, bound, s, w.Root, func(ctx context.Context) (*capability.FolderInspection, error) {
		return s.deps.Browser.Inspect(ctx, scope)
	})
	switch {
	case errors.Is(err, errNotRead):
		return seen, "", false, err
	case err != nil:
		var failure *rules.Failure
		return seen, rules.Cause(err), !errors.As(err, &failure) || failure.Unknown, nil
	}
	current, shown := s.state(ctx)
	if found == nil || found.Root != (capability.FolderRoot{Path: w.Root, Device: measured.Device, Inode: measured.Inode}) ||
		!shown || current.Computer.Generation != generation {
		return seen, rules.CodeRootChanged, false, nil
	}
	switch after, err := s.identity(ctx, bound, w.Root); {
	case errors.Is(err, repo.RootGone) || err == nil && after != measured:
		return seen, rules.CodeRootChanged, false, nil
	case err != nil:
		return seen, "", false, err
	}
	return *found, "", false, nil
}
