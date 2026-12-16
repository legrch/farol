package selftest

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// FileMutate is the one connector mutation of a fixture file under
// operation and call over its bound workspace: the connector's own response
// and its outcome.
type FileMutate func(context.Context, string, string, port.SelfTestFileRequest, *BoundWorkspace) (any, *port.SelfTestOutcome, error)

// MutateFileCommand writes, or edits, Run's fixture file once under
// OperationID and CallID. Valid is the operation ID syntax; Native is the
// scratch-bound native workspace; Load reads the original creation; Mutate
// is the connector mutation; Invalid and Unavailable are the boundary's
// refusals.
type MutateFileCommand struct {
	Run                  *Run
	OperationID, CallID  string
	Edit                 bool
	Owner                Owner
	Valid                func(string) bool
	Native               port.ScratchBoundMutableWorkspace
	Load                 func(context.Context, mutation.Identity) (*mutation.State, error)
	Mutate               FileMutate
	Invalid, Unavailable func() error
}

// MutateFileResult is the connector's own response, which the caller reads.
type MutateFileResult struct{ Response any }

// MutateFile owns one fixed fixture operation under the same run fence. Its
// new descriptor remains private until the original terminal is durably
// saved: only a confirmed durable completion of the expected kind and
// digest keeps it on the run. The result can carry a response beside its
// error.
func (v *Service) MutateFile(ctx context.Context, cmd MutateFileCommand) (*MutateFileResult, error) {
	if cmd.Invalid == nil || cmd.Unavailable == nil || cmd.Valid == nil || cmd.Load == nil || cmd.Mutate == nil {
		return nil, ErrUnavailable
	}
	r, operation := cmd.Run, cmd.OperationID
	if r == nil || ctx == nil || ctx.Err() != nil || !cmd.Valid(operation) || !cmd.Valid(cmd.CallID) || operation == r.operation {
		return nil, cmd.Invalid()
	}
	if cmd.Native == nil {
		return nil, cmd.Unavailable()
	}
	file, err := v.BeginFile(ctx, BeginFileCommand{Run: r, Edit: cmd.Edit, WriteHash: FileHash(FileBefore)})
	if err != nil {
		return nil, cmd.Unavailable()
	}
	defer file.End()
	bounded := file.Context()
	creation, err := cmd.Load(bounded, cmd.Owner.identity(mutation.ScopeOwnerSettings, r.operation))
	if err != nil {
		return nil, cmd.Unavailable()
	}
	prepared, err := mutation.NewScratchCleanup(creation)
	if err != nil {
		return nil, cmd.Unavailable()
	}
	binding := prepared.Binding()
	if binding.Creation.Identity != cmd.Owner.identity(mutation.ScopeOwnerSettings, r.operation) || binding.Creation.ComputerGeneration != file.Generation || binding.Creation.WorkspaceID != r.workspace || binding.Creation.RelativePath != mutation.ScratchPath(r.operation) || binding.Directory != file.Identity {
		return nil, cmd.Unavailable()
	}
	path := binding.Creation.RelativePath + "/check.txt"
	request := port.SelfTestFileRequest{WorkspaceID: r.workspace, RelativePath: path, Content: FileBefore}
	bound := &boundWorkspace{native: cmd.Native, binding: binding, directory: file.Directory, unavailable: cmd.Unavailable}
	if cmd.Edit {
		request = port.SelfTestFileRequest{WorkspaceID: r.workspace, RelativePath: path, Edit: true, ExpectedSHA256: FileHash(FileBefore), OldText: FileBefore, NewText: FileAfter}
		original := file.File
		bound.previous, bound.expected = file.Previous, &original
	}
	response, out, callErr := cmd.Mutate(bounded, operation, cmd.CallID, request, &BoundWorkspace{w: bound})
	if bound.previousCloseAttempted {
		_, _ = v.DropFileCustody(ctx, DropFileCustodyCommand{Run: r})
	}
	expectedKind, expectedHash := "write", FileHash(FileBefore)
	if cmd.Edit {
		expectedKind, expectedHash = "edit", FileHash(FileAfter)
	}
	confirmed := callErr == nil && out != nil && out.Phase == "completed" && out.Publication == "durable" && out.OperationID == operation && out.RelativePath == path && out.Receipt && out.ReceiptKind == expectedKind && out.AfterSHA256 == expectedHash && bound.published.Valid() && bound.custody != nil
	if confirmed {
		_, _ = v.KeepFile(ctx, KeepFileCommand{Run: r, Custody: bound.custody, File: bound.published, Hash: expectedHash, Operation: operation, Write: !cmd.Edit})
		bound.custody = nil
	}
	if bound.custody != nil {
		if err := bound.custody.Close(); err != nil {
			return nil, cmd.Unavailable()
		}
	}
	if !confirmed && callErr == nil && out != nil && out.Phase == "completed" {
		return nil, cmd.Unavailable()
	}
	return &MutateFileResult{Response: response}, callErr
}
