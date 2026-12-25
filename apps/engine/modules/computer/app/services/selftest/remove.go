package selftest

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// CleanupOutcome is the ordinary owner engine's result of one scratch
// cleanup, with the engine's own response for the caller.
type CleanupOutcome struct {
	Phase, Publication string
	Response           any
}

// CleanupEngine is the ordinary owner mutation engine of one cleanup: the
// removal of the empty scratch, or of the scratch and its one file.
type CleanupEngine struct {
	Scratch func(context.Context, string, store.ScratchCleanupWorkspace) (*CleanupOutcome, error)
	File    func(context.Context, string, mutation.ScratchFileInventory, store.ScratchDirectoryCustody, store.ScratchFileCustody, store.ScratchFileCleanupWorkspace) (*CleanupOutcome, error)
}

// Owner names the settings owner, profile and computer whose records a
// self-test reads.
type Owner struct{ OwnerID, ProfileID, ComputerID string }

// identity is the record identity of operation in scope under o.
func (o Owner) identity(scope, operation string) mutation.Identity {
	return mutation.Identity{Scope: scope, OperationID: operation, OwnerID: o.OwnerID, ProfileID: o.ProfileID, ComputerID: o.ComputerID}
}

// CleanupScratchCommand removes Run's fixture once, under the publication
// Generation (its decimal wire form). Native and FileNative are the native
// removals; Load reads the original records; Engine refreshes the approval
// and builds the owner engine; Invalid and Unavailable are the boundary's
// refusals.
type CleanupScratchCommand struct {
	Run                  *Run
	Generation           string
	Owner                Owner
	Native               store.ScratchCleanupWorkspace
	FileNative           store.ScratchFileCleanupWorkspace
	Load                 func(context.Context, mutation.Identity) (*mutation.State, error)
	Engine               func(context.Context, uint64) (*CleanupEngine, error)
	Invalid, Unavailable func() error
}

// CleanupScratchResult is the engine's response, nil when none is reported.
type CleanupScratchResult struct{ Response *CleanupOutcome }

// CleanupScratch is the sole cleanup of a run. The run owns the exclusion
// gate before creation and until cleanup has a durable completed terminal.
// A refusal, cancellation or unknown retains the original fixture and run
// fence; neither action is replayed. The result can carry a response beside
// its error.
func (v *Service) CleanupScratch(ctx context.Context, cmd CleanupScratchCommand) (*CleanupScratchResult, error) {
	if cmd.Invalid == nil || cmd.Unavailable == nil || cmd.Load == nil || cmd.Engine == nil {
		return nil, ErrUnavailable
	}
	if cmd.Run == nil || ctx == nil || ctx.Err() != nil {
		return nil, cmd.Unavailable()
	}
	generation, ok := parseGeneration(cmd.Generation)
	if !ok {
		return nil, cmd.Invalid()
	}
	if cmd.Native == nil {
		return nil, cmd.Unavailable()
	}
	cleanup, err := v.BeginCleanup(ctx, BeginCleanupCommand{Run: cmd.Run, Generation: generation})
	if err != nil {
		return nil, cmd.Unavailable()
	}
	var out *CleanupOutcome
	defer func() {
		cleanup.Finish(out != nil && out.Phase == string(mutation.Completed) && out.Publication == "durable")
	}()
	out, err = v.cleanup(ctx, cmd, cleanup, generation)
	return &CleanupScratchResult{Response: out}, err
}

func (v *Service) cleanup(ctx context.Context, cmd CleanupScratchCommand, cleanup *BeginCleanupResult, generation uint64) (*CleanupOutcome, error) {
	run, bounded := cmd.Run, cleanup.Context()
	if err := cleanup.Directory.Check(cleanup.Identity); err != nil {
		return nil, err
	}
	engine, err := cmd.Engine(bounded, generation)
	if err != nil {
		return nil, err
	}
	durable := func(out *CleanupOutcome, err error) bool {
		return err == nil && out != nil && out.Phase == string(mutation.Completed) && out.Publication == "durable"
	}
	if cleanup.HasFile {
		if cmd.FileNative == nil {
			return nil, cmd.Unavailable()
		}
		creation, e1 := cmd.Load(bounded, cmd.Owner.identity(mutation.ScopeOwnerSettings, run.operation))
		file, e2 := cmd.Load(bounded, cmd.Owner.identity(mutation.ScopeConnector, cleanup.FileOperation))
		if e1 != nil || e2 != nil {
			return nil, cmd.Unavailable()
		}
		inventory, e := mutation.NewScratchFileInventory(creation, file, cleanup.FileIdentity)
		if e != nil || inventory == nil || inventory.Creation.Directory != cleanup.Identity || inventory.SHA256 != cleanup.FileHash {
			return nil, cmd.Unavailable()
		}
		worker := &fileRemoval{owner: cleanup.Owner, native: cmd.FileNative, directory: cleanup.Directory, file: cleanup.File}
		out, err := engine.File(bounded, run.workspace, *inventory, cleanup.Directory, cleanup.File, worker)
		if worker.closeAttempted {
			_, _ = v.DropCustody(ctx, DropCustodyCommand{Run: run, File: true})
		}
		if durable(out, err) && !worker.closed {
			return nil, cmd.Unavailable()
		}
		return out, err
	}
	worker := &scratchRemoval{owner: cleanup.Owner, native: cmd.Native, custody: cleanup.Directory}
	out, err := engine.Scratch(bounded, run.workspace, worker)
	if worker.closeAttempted {
		// Close belongs to the original attempt even when its result is
		// unknown. Never close that same descriptor a second time at shutdown.
		_, _ = v.DropCustody(ctx, DropCustodyCommand{Run: run})
	}
	if durable(out, err) && !worker.closed {
		return nil, cmd.Unavailable()
	}
	return out, err
}

// parseGeneration reads a publication generation in its exact decimal form.
func parseGeneration(value string) (uint64, bool) {
	generation, err := strconv.ParseUint(value, 10, 64)
	return generation, err == nil && generation <= mutation.MaxSafeInteger && strconv.FormatUint(generation, 10) == value
}

// scratchRemoval keeps the original profile owner alive through native
// removal and fd close. Once the callback starts, any lost outer result is
// unknown: the filesystem effect may have occurred.
type scratchRemoval struct {
	owner          StageOwner
	native         store.ScratchCleanupWorkspace
	custody        store.ScratchDirectoryCustody
	closed         bool
	closeAttempted bool
}

// RemoveEmptyScratch removes the empty scratch once in the owner's
// descriptor and closes the original directory custody before the engine's
// terminal save.
func (w *scratchRemoval) RemoveEmptyScratch(ctx context.Context, request store.ScratchCleanupRequest) error {
	if w == nil || w.owner == nil || w.native == nil || w.custody == nil || request.WithPublication == nil {
		return authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")
	}
	if err := w.custody.Check(request.Binding.Directory); err != nil {
		return err
	}
	guard := request.WithPublication
	request.WithPublication = func(ctx context.Context, publish func() error) error {
		return guard(ctx, func() error {
			if err := w.custody.Check(request.Binding.Directory); err != nil {
				return err
			}
			return publish()
		})
	}
	entered := false
	var callbackErr error
	err := w.owner.Run(ctx, func(ctx context.Context, _ int, _ port.Root) error {
		entered = true
		callbackErr = w.native.RemoveEmptyScratch(ctx, request)
		return callbackErr
	})
	if entered && err != nil {
		if callbackErr != nil && onlyCallbackError(err, callbackErr) {
			return callbackErr
		}
		return authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
	}
	if err == nil {
		// This close is part of the original attempt and must precede the
		// service's single terminal Save. Never report durable completion if
		// descriptor closure is not confirmed.
		w.closeAttempted = true
		if err := w.custody.Close(); err != nil {
			return authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
		}
		w.closed = true
	}
	return err
}

// fileRemoval joins the profile owner around one native file cleanup. Both
// original handles are closed before the engine saves its terminal.
type fileRemoval struct {
	owner          StageOwner
	native         store.ScratchFileCleanupWorkspace
	directory      store.ScratchDirectoryCustody
	file           store.ScratchFileCustody
	closeAttempted bool
	closed         bool
}

// RemoveScratchFile removes the scratch and its file once in the owner's
// descriptor, then closes both original handles.
func (w *fileRemoval) RemoveScratchFile(ctx context.Context, request store.ScratchFileCleanupRequest) error {
	if w == nil || w.owner == nil || w.native == nil || w.directory == nil || w.file == nil {
		return authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")
	}
	request.DirectoryHold, request.FileHold = w.directory, w.file
	entered := false
	var callbackErr error
	err := w.owner.Run(ctx, func(ctx context.Context, _ int, _ port.Root) error {
		entered = true
		callbackErr = w.native.RemoveScratchFile(ctx, request)
		return callbackErr
	})
	if entered && err != nil {
		if callbackErr != nil && onlyCallbackError(err, callbackErr) {
			return callbackErr
		}
		return authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
	}
	if err != nil {
		return err
	}
	w.closeAttempted = true
	fileErr := w.file.Close()
	dirErr := w.directory.Close()
	if fileErr != nil || dirErr != nil {
		return authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
	}
	w.closed = true
	return nil
}

// onlyCallbackError: a profile check or descriptor close error joined to the
// native result can make an otherwise known native refusal uncertain.
// Preserve a refusal only when the outer owner returned that error alone.
func onlyCallbackError(err, callback error) bool {
	target, ok := errorLeaf(callback)
	if !ok {
		return false
	}
	actual, ok := errorLeaf(err)
	return ok && errors.Is(actual, target)
}

func errorLeaf(err error) (error, bool) {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		parts := joined.Unwrap()
		if len(parts) != 1 {
			return nil, false
		}
		return errorLeaf(parts[0])
	}
	if inner := errors.Unwrap(err); inner != nil {
		return errorLeaf(inner)
	}
	return err, err != nil
}
