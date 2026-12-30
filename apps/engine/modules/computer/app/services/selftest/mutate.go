package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// fileMutate is the one connector mutation of a fixture file under
// operation and call as the run's own check.
type fileMutate func(ctx context.Context, operation, call string, request selftest.FileInput, run capability.SelfTestRun) (*selftest.Outcome, error)

// fileRequestValid reports request one of the two fixture operations: the
// write of the original text without an expected digest, or its one edit
// from the original's digest.
func fileRequestValid(request selftest.FileInput) bool {
	if request.Edit {
		return request.ExpectedSHA256 == FileHash(FileBefore) && request.OldText == FileBefore && request.NewText == FileAfter
	}
	return request.Content == FileBefore
}

// fileRun is r's run of request over bounded.
func (v *Service) fileRun(r *Run, bounded *workspaceHandle, request selftest.FileInput) capability.SelfTestRun {
	binding := bounded.Binding()
	return capability.SelfTestRun{Workspace: r.Workspace(), OperationID: r.Operation(), Owner: r.Owner(), Native: bounded, Generation: binding.Creation.ComputerGeneration,
		Bound: bounded.Bound() && binding.Valid() && binding.Creation.Identity.OperationID == r.Operation() && binding.Creation.WorkspaceID == r.Workspace() && fileRequestValid(request),
		Owns:  v.owns(r)}
}

// owns is Owns of r, for the owner that admits r's attempt.
func (v *Service) owns(r *Run) func() bool {
	return func() bool {
		out, _ := ForRun(v, r).Owns(context.Background(), OwnsQuery{})
		return out.Owns
	}
}

// fileMutation writes, or edits, run's fixture file once under operation and
// call. valid is the operation ID syntax; native is the scratch-bound native
// workspace; load reads the original creation; mutate is the connector
// mutation; invalid and unavailable are the boundary's refusals.
type fileMutation struct {
	run                  *Run
	operation, call      string
	edit                 bool
	owner                Owner
	valid                func(string) bool
	native               store.ScratchBoundMutableWorkspace
	load                 func(context.Context, mutation.Identity) (*mutation.State, error)
	mutate               fileMutate
	invalid, unavailable func() error
}

// mutateFile owns one fixed fixture operation under the same run fence. Its
// new descriptor remains private until the original terminal is durably
// saved: only a confirmed durable completion of the expected kind and
// digest keeps it on the run. The connector's outcome, nil when none is
// reported, can come beside an error.
func (v *Service) mutateFile(ctx context.Context, cmd fileMutation) (*selftest.Outcome, error) {
	if cmd.invalid == nil || cmd.unavailable == nil || cmd.valid == nil || cmd.load == nil || cmd.mutate == nil {
		return nil, ErrUnavailable
	}
	r, operation := cmd.run, cmd.operation
	if r == nil || ctx == nil || ctx.Err() != nil || !cmd.valid(operation) || !cmd.valid(cmd.call) || operation == r.operation {
		return nil, cmd.invalid()
	}
	if cmd.native == nil {
		return nil, cmd.unavailable()
	}
	file, err := v.beginFile(ctx, r, cmd.edit, FileHash(FileBefore))
	if err != nil {
		return nil, cmd.unavailable()
	}
	defer file.End()
	bounded := file.Context()
	creation, err := cmd.load(bounded, cmd.owner.identity(mutation.ScopeOwnerSettings, r.operation))
	if err != nil {
		return nil, cmd.unavailable()
	}
	prepared, err := mutation.NewScratchCleanup(creation)
	if err != nil {
		return nil, cmd.unavailable()
	}
	binding := prepared.Binding()
	if binding.Creation.Identity != cmd.owner.identity(mutation.ScopeOwnerSettings, r.operation) || binding.Creation.ComputerGeneration != file.generation || binding.Creation.WorkspaceID != r.workspace || binding.Creation.RelativePath != mutation.ScratchPath(r.operation) || binding.Directory != file.identity {
		return nil, cmd.unavailable()
	}
	path := binding.Creation.RelativePath + "/check.txt"
	request := selftest.FileInput{WorkspaceID: r.workspace, RelativePath: path, Content: FileBefore}
	bound := &boundWorkspace{native: cmd.native, binding: binding, directory: file.directory, unavailable: cmd.unavailable}
	if cmd.edit {
		request = selftest.FileInput{WorkspaceID: r.workspace, RelativePath: path, Edit: true, ExpectedSHA256: FileHash(FileBefore), OldText: FileBefore, NewText: FileAfter}
		original := file.file
		bound.previous, bound.expected = file.previous, &original
	}
	out, callErr := cmd.mutate(bounded, operation, cmd.call, request, v.fileRun(r, &workspaceHandle{w: bound}, request))
	if bound.previousCloseAttempted {
		_ = v.dropFileCustody(r)
	}
	expectedKind, expectedHash := "write", FileHash(FileBefore)
	if cmd.edit {
		expectedKind, expectedHash = "edit", FileHash(FileAfter)
	}
	confirmed := callErr == nil && out != nil && out.Phase == "completed" && out.Publication == "durable" && out.OperationID == operation && out.RelativePath == path && out.Receipt && out.ReceiptKind == expectedKind && out.AfterSHA256 == expectedHash && bound.published.Valid() && bound.custody != nil
	if confirmed {
		_ = v.keepFile(r, keptFile{custody: bound.custody, file: bound.published, hash: expectedHash, operation: operation, write: !cmd.edit})
		bound.custody = nil
	}
	if bound.custody != nil {
		if err := bound.custody.Close(); err != nil {
			return nil, cmd.unavailable()
		}
	}
	if !confirmed && callErr == nil && out != nil && out.Phase == "completed" {
		return nil, cmd.unavailable()
	}
	return out, callErr
}
