package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/modules/computer/app/port"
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
func (r *selfTestRunLease) mutateFixture(ctx context.Context, connector *computerConnector, slot *connectorSlot, operation, call string, edit bool) (*mutationct.ConnectorResponse, error) {
	if r == nil || r.ledger == nil || r.ledger.computer == nil || ctx == nil || ctx.Err() != nil || connector == nil || connector.mutations != r.ledger || slot == nil || !desktop.ValidID(operation) || !desktop.ValidID(call) || operation == r.operation {
		return nil, mutationInvalid()
	}
	s := r.ledger
	native, ok := s.dependencies.native.(port.ScratchBoundMutableWorkspace)
	if !ok || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	held := s.lockLedger()
	original := held.Record(r.operation)
	if s.selfTestRun != r || r.active || r.cleanupStarted || r.ctx.Err() != nil || s.stagePending || s.stageClosed || held.State().Frozen || held.State().Draining || held.State().Reserved || held.State().Retired != nil || r.scratchCustody == nil || !r.scratchIdentity.Valid() || original == nil || !original.stageScratch || !original.scratchCreated || original.selfTestRun != r || original.pending || !original.settled || original.scratch == nil || original.workspace != r.workspace || (edit && (r.fixtureEditStarted || r.fixtureWriteHash != selfTestFileHash(selfTestFileBefore) || !r.fixtureFileIdentity.Valid() || r.fixtureCustody == nil)) || (!edit && r.fixtureWriteStarted) {
		held.Leave()
		return nil, workspacect.StoreUnavailable()
	}
	for id, previous := range held.Records() {
		if id != r.operation && !stagingPriorEligible(previous) {
			held.Leave()
			return nil, workspacect.StoreUnavailable()
		}
	}
	if edit {
		r.fixtureEditStarted = true
	} else {
		r.fixtureWriteStarted = true
	}
	r.active, r.callDone = true, make(chan struct{})
	done, generation, directory, previous, originalFile := r.callDone, original.generation, r.scratchCustody, r.fixtureCustody, r.fixtureFileIdentity
	held.Leave()
	boundedCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(r.ctx, cancel)
	defer func() {
		stop()
		cancel()
		held := s.lockLedger()
		r.active = false
		close(done)
		held.Leave()
	}()
	identity := state.Identity{Scope: state.ScopeOwnerSettings, OperationID: r.operation, OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID}
	creation, err := s.dependencies.repository.Load(boundedCtx, identity)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	prepared, err := state.NewScratchCleanup(creation)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	binding := prepared.Binding()
	if binding.Creation.Identity != identity || binding.Creation.ComputerGeneration != generation || binding.Creation.WorkspaceID != r.workspace || binding.Creation.RelativePath != state.ScratchPath(r.operation) || binding.Directory != r.scratchIdentity {
		return nil, workspacect.StoreUnavailable()
	}
	path := binding.Creation.RelativePath + "/check.txt"
	var op mutationct.Operation = mutationct.Write{RelativePath: path, Content: selfTestFileBefore}
	adapter := &selfTestBoundWorkspace{native: native, binding: binding, directory: directory}
	if edit {
		op = mutationct.Edit{RelativePath: path, ExpectedSHA256: selfTestFileHash(selfTestFileBefore), Edits: []mutationct.TextEdit{{OldText: selfTestFileBefore, NewText: selfTestFileAfter}}}
		adapter.previous, adapter.expected = previous, &originalFile
	}
	out, callErr := connector.mutateForSelfTest(boundedCtx, slot, operation, call, mutationct.ConnectorRequest{WorkspaceID: r.workspace, Operation: op}, r, adapter)
	if adapter.previousCloseAttempted {
		held = s.lockLedger()
		r.fixtureCustody = nil
		held.Leave()
	}
	expectedKind, expectedHash := "write", selfTestFileHash(selfTestFileBefore)
	if edit {
		expectedKind, expectedHash = "edit", selfTestFileHash(selfTestFileAfter)
	}
	confirmed := callErr == nil && out != nil && out.Phase == "completed" && out.Publication == "durable" && out.OperationID == operation && out.RelativePath == path && out.Receipt != nil && out.Receipt.Operation == expectedKind && out.Receipt.AfterSHA256 == expectedHash && adapter.published.Valid() && adapter.custody != nil
	if confirmed {
		held = s.lockLedger()
		r.fixtureCustody, r.fixtureFileIdentity, r.fixtureFileHash, r.fixtureOperation = adapter.custody, adapter.published, expectedHash, operation
		if !edit {
			r.fixtureWriteHash = expectedHash
		}
		held.Leave()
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
