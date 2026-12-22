package selftest

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/port"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// errUnknown is a check that cannot be made: its outcome is unknown.
var errUnknown = errors.New("selftest: check unavailable")

// Select selects the workspace contract of one check over workspace, for
// binding: the catalogue's when catalogue is set, else kind's.
type Select = func(ctx context.Context, workspace port.Workspace, binding port.TaskBinding, kind authority.Capability, catalogue bool) (*workspacect.Contract, error)

// Workspace makes the self-test workspace checks of one connector slot over
// its route's workspace. Each check borrows the run's fixture custody
// through a private adapter that refuses every other path.
type Workspace struct {
	// Execution is the slot's current execution.
	Execution func() connector.Execution
	// Native is the route's workspace.
	Native port.Workspace
	Select Select
}

// Bound reports the route's workspace can serve kind over a run's fixture
// custody.
func (w Workspace) Bound(kind port.SelfTestCheckKind) bool {
	switch kind {
	case port.SelfTestRead:
		native, ok := w.Native.(port.ScratchBoundWorkspace)
		return ok && native != nil
	case port.SelfTestList:
		list, _ := w.Native.(port.ScratchBoundList)
		return list != nil
	case port.SelfTestSearch:
		search, _ := w.Native.(port.ScratchBoundSearch)
		return search != nil
	}
	return true
}

// Check makes one check's connector call and keeps its content-free facts.
// Its errors are classified; a check it cannot make is unknown.
func (w Workspace) Check(ctx context.Context, r port.SelfTestCheckInput) (*port.SelfTestCheck, error) {
	if w.Execution == nil || w.Select == nil {
		return nil, errUnknown
	}
	e := w.Execution()
	epoch, err := strconv.ParseUint(e.TaskEpoch, 10, 64)
	if err != nil || strconv.FormatUint(epoch, 10) != e.TaskEpoch {
		return nil, w.unknown(r.Kind)
	}
	generation, err := strconv.ParseUint(e.Generation, 10, 64)
	if err != nil || strconv.FormatUint(generation, 10) != e.Generation {
		return nil, w.unknown(r.Kind)
	}
	binding := port.TaskBinding{Identity: authority.Identity{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch}, ParticipantID: e.ParticipantID, TurnID: e.TurnID}
	workspace, capability, catalogue := w.Native, authority.Read, false
	switch r.Kind {
	case port.SelfTestRead:
		native, ok := w.Native.(port.ScratchBoundWorkspace)
		if !ok || native == nil {
			return nil, Failure(workspacect.StoreUnavailable())
		}
		workspace = &readWorkspace{native: native, workspace: r.WorkspaceID, binding: r.Binding}
	case port.SelfTestList, port.SelfTestSearch:
		list, _ := w.Native.(port.ScratchBoundList)
		search, _ := w.Native.(port.ScratchBoundSearch)
		if r.Kind == port.SelfTestList && list == nil || r.Kind == port.SelfTestSearch && search == nil {
			return nil, errUnknown
		}
		workspace = &searchListWorkspace{list: list, search: search, workspace: r.WorkspaceID, binding: r.Binding}
		capability = authority.List
		if r.Kind == port.SelfTestSearch {
			capability = authority.Search
		}
	case port.SelfTestCatalogue:
		catalogue = true
	case port.SelfTestBootstrap:
	default:
		return nil, errUnknown
	}
	contract, err := w.Select(ctx, workspace, binding, capability, catalogue)
	if err != nil {
		return nil, Failure(err)
	}
	out := &port.SelfTestCheck{}
	switch r.Kind {
	case port.SelfTestRead:
		read, err := contract.Read(ctx, workspacect.ReadRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch, ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath})
		if err != nil {
			return nil, Failure(err)
		}
		if read == nil {
			return nil, nil
		}
		out.Text, out.Bytes, out.SHA256, out.Paged = read.Text, read.Bytes, read.SHA256, read.Page != nil
	case port.SelfTestCatalogue:
		listed, err := contract.Catalogue(ctx, workspacect.CatalogueRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch, ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: r.CallID})
		out.Match, out.MatchCode = listed.Match(r.WorkspaceID, r.Mismatch)
		if err != nil {
			return nil, Failure(err)
		}
	case port.SelfTestBootstrap:
		boot, err := contract.Bootstrap(ctx, workspacect.BootstrapRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch, ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativeDirectory: r.RelativePath})
		if err != nil {
			return nil, Failure(err)
		}
		if boot != nil {
			out.Complete, out.WorkspaceID, out.RelativeDirectory = boot.Complete, boot.WorkspaceID, boot.RelativeDirectory
		}
	case port.SelfTestList:
		list, err := contract.List(ctx, workspacect.ListRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch, ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath})
		if err != nil {
			return nil, Failure(err)
		}
		if list != nil {
			out.Truncated, out.Entries = list.Truncated, append([]string(nil), list.Entries...)
		}
	case port.SelfTestSearch:
		found, err := contract.Search(ctx, workspacect.SearchRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch, ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath, Pattern: r.Pattern})
		if err != nil {
			return nil, Failure(err)
		}
		if found != nil {
			out.ResultLimited, out.ScanLimited = found.ResultLimited, found.ScanLimited
			for _, m := range found.Matches {
				out.Matches = append(out.Matches, port.SelfTestMatch{Path: m.Path, Line: m.Line, Text: m.Text, Truncated: m.Truncated})
			}
		}
	}
	return out, nil
}

// unknown is a read whose execution cannot be parsed: the store's refusal,
// as the read always answered it; any other check is unknown.
func (Workspace) unknown(kind port.SelfTestCheckKind) error {
	if kind == port.SelfTestRead {
		return Failure(workspacect.StoreUnavailable())
	}
	return errUnknown
}

// readWorkspace is private to one admitted read; it cannot be selected by a
// renderer or used to read a different file through the retained custody.
type readWorkspace struct {
	native    port.ScratchBoundWorkspace
	workspace string
	binding   port.ScratchReadBinding
}

func (w *readWorkspace) Read(ctx context.Context, request port.ReadRequest) (*port.ReadResponse, error) {
	if w == nil || w.native == nil || request.Workspace.WorkspaceID != w.workspace || request.RelativePath != mutation.ScratchPath(w.binding.RunID)+"/check.txt" || request.Range != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return w.native.ReadScratch(ctx, request, w.binding)
}

func (*readWorkspace) List(context.Context, port.ListRequest) (*port.ListResponse, error) {
	return nil, workspacect.StoreUnavailable()
}

// searchListWorkspace lists or searches only the run's fixture.
type searchListWorkspace struct {
	list      port.ScratchBoundList
	search    port.ScratchBoundSearch
	workspace string
	binding   port.ScratchReadBinding
}

func (*searchListWorkspace) Read(context.Context, port.ReadRequest) (*port.ReadResponse, error) {
	return nil, workspacect.StoreUnavailable()
}

func (w *searchListWorkspace) List(ctx context.Context, request port.ListRequest) (*port.ListResponse, error) {
	if w.list == nil || request.Workspace.WorkspaceID != w.workspace || request.RelativePath != mutation.ScratchPath(w.binding.RunID) {
		return nil, workspacect.StoreUnavailable()
	}
	return w.list.ListScratch(ctx, request, w.binding)
}

func (w *searchListWorkspace) Search(ctx context.Context, request port.SearchRequest) (*port.SearchResponse, error) {
	leaf := mutation.ScratchPath(w.binding.RunID)
	if w.search == nil || request.Workspace.WorkspaceID != w.workspace || (request.RelativePath != leaf+"/check.txt" && request.RelativePath != leaf) {
		return nil, workspacect.StoreUnavailable()
	}
	return w.search.SearchScratch(ctx, request, w.binding)
}
