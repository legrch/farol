package workspace

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var (
	// errUnknown is a check that cannot be made: its outcome is unknown.
	errUnknown = errors.New("selftest: check unavailable")
	// errFixture is a request that leaves the run's fixture. It is no authority
	// refusal, so the boundary shows it as a failed helper.
	errFixture = errors.New("selftest: outside the fixture")
)

// SelfTest is the owner of the workspaces as the self-test asks it for the
// checks of one connector slot, over its route's workspace. Each check borrows
// the run's fixture custody through a private adapter that refuses every other
// path.
type SelfTest struct {
	// Execution is the slot's current execution.
	Execution func() connector.Execution
	// Native is the route's workspace. Scratch reads the run's fixture in the
	// same files; a root without a workspace has neither.
	Native  store.Workspace
	Scratch store.ScratchReader
	Call    capability.SelfTestCalls
}

var _ capability.SelfTestChecks = SelfTest{}

// Bound reports the workspace can serve kind over a run's fixture custody.
func (w SelfTest) Bound(kind client.SelfTestCheckKind) bool {
	switch kind {
	case client.SelfTestRead, client.SelfTestList, client.SelfTestSearch:
		return w.Scratch != nil
	}
	return true
}

// Check makes one check's connector call and keeps its content-free facts.
// Its errors are classified; a check it cannot make is unknown.
func (w SelfTest) Check(ctx context.Context, r client.SelfTestCheckInput) (*client.SelfTestCheck, error) {
	if w.Execution == nil || w.Call == nil {
		return nil, errUnknown
	}
	e := w.Execution()
	epoch, err := strconv.ParseUint(e.TaskEpoch, 10, 64)
	if err != nil || strconv.FormatUint(epoch, 10) != e.TaskEpoch {
		return nil, unknownCheck(r.Kind)
	}
	generation, err := strconv.ParseUint(e.Generation, 10, 64)
	if err != nil || strconv.FormatUint(generation, 10) != e.Generation {
		return nil, unknownCheck(r.Kind)
	}
	call := capability.SelfTestCall{Workspace: w.Native, Generation: generation, Capability: authority.Read, Input: r,
		Binding: peer.TaskBinding{Identity: authority.Identity{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch}, ParticipantID: e.ParticipantID, TurnID: e.TurnID}}
	switch r.Kind {
	case client.SelfTestRead:
		if w.Scratch == nil {
			return nil, unknownCheck(r.Kind)
		}
		call.Workspace = &fixtureRead{native: w.Scratch, workspace: r.WorkspaceID, binding: r.Binding}
	case client.SelfTestList, client.SelfTestSearch:
		if w.Scratch == nil {
			return nil, errUnknown
		}
		call.Workspace = &fixtureScan{native: w.Scratch, workspace: r.WorkspaceID, binding: r.Binding}
		call.Capability = authority.List
		if r.Kind == client.SelfTestSearch {
			call.Capability = authority.Search
		}
	case client.SelfTestCatalogue, client.SelfTestBootstrap:
	default:
		return nil, errUnknown
	}
	return w.Call(ctx, call)
}

// unknownCheck is a check whose execution or workspace cannot serve it: for a
// read the store's refusal, as the read always answered it; any other check is
// unknown.
func unknownCheck(kind client.SelfTestCheckKind) error {
	if kind == client.SelfTestRead {
		return &mutation.SelfTestFailure{Workspace: &mutation.SelfTestCode{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Retry: "never"}}
	}
	return errUnknown
}

// scratchOnly refuses every read of a workspace. Each check of the fixture
// serves only its own and leaves the rest refused.
type scratchOnly struct{}

func (scratchOnly) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	return nil, errFixture
}

func (scratchOnly) List(context.Context, store.ListRequest) (*store.ListResponse, error) {
	return nil, errFixture
}

func (scratchOnly) Inspect(context.Context, store.ListRequest) (*store.DirectoryBinding, error) {
	return nil, errFixture
}

func (scratchOnly) Search(context.Context, store.SearchRequest) (*store.SearchResponse, error) {
	return nil, errFixture
}

func (scratchOnly) AuthorizeReadDiagnostic(context.Context, store.ReadRequest) error {
	return errFixture
}

func (scratchOnly) BindReadDiagnostic(store.ReadRequest, store.ReadDiagnosticSnapshot) (string, error) {
	return "", errFixture
}

// fixtureRead is private to one admitted read; it cannot be selected by a
// renderer or used to read a different file through the retained custody.
type fixtureRead struct {
	scratchOnly
	native    store.ScratchReader
	workspace string
	binding   store.ScratchReadBinding
}

func (w *fixtureRead) Read(ctx context.Context, request store.ReadRequest) (*store.ReadResponse, error) {
	if w == nil || w.native == nil || request.Workspace.WorkspaceID != w.workspace || request.RelativePath != mutation.ScratchPath(w.binding.RunID)+"/check.txt" || request.Range != nil {
		return nil, errFixture
	}
	return w.native.ReadScratch(ctx, request, w.binding)
}

// fixtureScan lists or searches only the run's fixture.
type fixtureScan struct {
	scratchOnly
	native    store.ScratchReader
	workspace string
	binding   store.ScratchReadBinding
}

func (w *fixtureScan) List(ctx context.Context, request store.ListRequest) (*store.ListResponse, error) {
	if w.native == nil || request.Workspace.WorkspaceID != w.workspace || request.RelativePath != mutation.ScratchPath(w.binding.RunID) {
		return nil, errFixture
	}
	return w.native.ListScratch(ctx, request, w.binding)
}

func (w *fixtureScan) Search(ctx context.Context, request store.SearchRequest) (*store.SearchResponse, error) {
	leaf := mutation.ScratchPath(w.binding.RunID)
	if w.native == nil || request.Workspace.WorkspaceID != w.workspace || (request.RelativePath != leaf+"/check.txt" && request.RelativePath != leaf) {
		return nil, errFixture
	}
	return w.native.SearchScratch(ctx, request, w.binding)
}
