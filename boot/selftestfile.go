package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
)

const selfTestFileBefore = "Farol self-test\n"
const selfTestFileAfter = "Farol self-test verified\n"

func selfTestFileHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func validSelfTestFileOperation(op mutationct.Operation) bool {
	switch v := op.(type) {
	case mutationct.Write:
		return v.Content == selfTestFileBefore && v.ExpectedSHA256 == nil
	case mutationct.Edit:
		return v.ExpectedSHA256 == selfTestFileHash(selfTestFileBefore) && len(v.Edits) == 1 && v.Edits[0].OldText == selfTestFileBefore && v.Edits[0].NewText == selfTestFileAfter
	default:
		return false
	}
}

// mutateFixture owns one fixed operation under the same run fence. Its new
// descriptor remains private until the original terminal is durably saved.
func (s *SettingsMutationIngress) mutateFixture(ctx context.Context, r *selfTestRunLease, connector *computerConnector, slot *connectorSlot, operation, call string, edit bool) (*mutationct.ConnectorResponse, error) {
	if s == nil || s.computer == nil || r == nil || ctx == nil || ctx.Err() != nil || connector == nil || connector.mutations != s || slot == nil || !desktop.ValidID(operation) || !desktop.ValidID(call) || operation == r.Operation() {
		return nil, mutationInvalid()
	}
	native, ok := s.dependencies.native.(port.ScratchBoundMutableWorkspace)
	if !ok || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	file, err := s.selftest.BeginFile(ctx, selftestsvc.BeginFileCommand{Run: r, Edit: edit, WriteHash: selfTestFileHash(selfTestFileBefore)})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	defer file.End()
	boundedCtx, generation, directory, directoryIdentity, previous, originalFile := file.Context(), file.Generation, file.Directory, file.Identity, file.Previous, file.File
	identity := state.Identity{Scope: state.ScopeOwnerSettings, OperationID: r.Operation(), OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID}
	creation, err := s.dependencies.repository.Load(boundedCtx, identity)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	prepared, err := state.NewScratchCleanup(creation)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	binding := prepared.Binding()
	if binding.Creation.Identity != identity || binding.Creation.ComputerGeneration != generation || binding.Creation.WorkspaceID != r.Workspace() || binding.Creation.RelativePath != state.ScratchPath(r.Operation()) || binding.Directory != directoryIdentity {
		return nil, workspacect.StoreUnavailable()
	}
	path := binding.Creation.RelativePath + "/check.txt"
	var op mutationct.Operation = mutationct.Write{RelativePath: path, Content: selfTestFileBefore}
	adapter := &selfTestBoundWorkspace{native: native, binding: binding, directory: directory}
	if edit {
		op = mutationct.Edit{RelativePath: path, ExpectedSHA256: selfTestFileHash(selfTestFileBefore), Edits: []mutationct.TextEdit{{OldText: selfTestFileBefore, NewText: selfTestFileAfter}}}
		adapter.previous, adapter.expected = previous, &originalFile
	}
	out, callErr := connector.mutateForSelfTest(boundedCtx, slot, operation, call, mutationct.ConnectorRequest{WorkspaceID: r.Workspace(), Operation: op}, r, adapter)
	if adapter.previousCloseAttempted {
		_, _ = s.selftest.DropFileCustody(ctx, selftestsvc.DropFileCustodyCommand{Run: r})
	}
	expectedKind, expectedHash := "write", selfTestFileHash(selfTestFileBefore)
	if edit {
		expectedKind, expectedHash = "edit", selfTestFileHash(selfTestFileAfter)
	}
	confirmed := callErr == nil && out != nil && out.Phase == "completed" && out.Publication == "durable" && out.OperationID == operation && out.RelativePath == path && out.Receipt != nil && out.Receipt.Operation == expectedKind && out.Receipt.AfterSHA256 == expectedHash && adapter.published.Valid() && adapter.custody != nil
	if confirmed {
		_, _ = s.selftest.KeepFile(ctx, selftestsvc.KeepFileCommand{Run: r, Custody: adapter.custody, File: adapter.published, Hash: expectedHash, Operation: operation, Write: !edit})
		adapter.custody = nil
	}
	if adapter.custody != nil {
		if err := adapter.custody.Close(); err != nil {
			return nil, workspacect.StoreUnavailable()
		}
	}
	if !confirmed && callErr == nil && out != nil && out.Phase == "completed" {
		return nil, workspacect.StoreUnavailable()
	}
	return out, callErr
}
