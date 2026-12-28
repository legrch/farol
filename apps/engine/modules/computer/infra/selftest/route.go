package selftest

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// errUnknown is a check that this bridge has no call for: its outcome is
// unknown.
var errUnknown = errors.New("selftest: check unavailable")

// Selectable is one slot's route as the workspace checks select over it.
type Selectable[R any] interface {
	Over(store.Workspace) R
	Contract(context.Context, peer.TaskBinding, authority.Capability) (*workspacect.Contract, error)
	Catalogue(context.Context, peer.TaskBinding) (*workspacect.Contract, error)
}

// Calls makes each check's call on the route of a slot. Each call reads the
// route again and copies it with the check's own workspace; only a catalogue
// check selects the catalogue's contract. Its errors are classified.
func Calls[R Selectable[R]](route func() R) capability.SelfTestCalls {
	return func(ctx context.Context, call capability.SelfTestCall) (*client.SelfTestCheck, error) {
		selected := route().Over(call.Workspace)
		var contract *workspacect.Contract
		var err error
		if call.Input.Kind == client.SelfTestCatalogue {
			contract, err = selected.Catalogue(ctx, call.Binding)
		} else {
			contract, err = selected.Contract(ctx, call.Binding, call.Capability)
		}
		if err != nil {
			return nil, Failure(err)
		}
		return check(ctx, contract, call)
	}
}

// check makes the one call of a check and keeps its content-free facts.
func check(ctx context.Context, contract *workspacect.Contract, call capability.SelfTestCall) (*client.SelfTestCheck, error) {
	b, r, generation := call.Binding, call.Input, call.Generation
	out := &client.SelfTestCheck{}
	switch r.Kind {
	case client.SelfTestRead:
		read, err := contract.Read(ctx, workspacect.ReadRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath})
		if err != nil {
			return nil, Failure(err)
		}
		if read == nil {
			return nil, nil
		}
		out.Text, out.Bytes, out.SHA256, out.Paged = read.Text, read.Bytes, read.SHA256, read.Page != nil
	case client.SelfTestCatalogue:
		listed, err := contract.Catalogue(ctx, workspacect.CatalogueRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: generation, CallID: r.CallID})
		out.Match, out.MatchCode = listed.Match(r.WorkspaceID, r.Mismatch)
		if err != nil {
			return nil, Failure(err)
		}
	case client.SelfTestBootstrap:
		boot, err := contract.Bootstrap(ctx, workspacect.BootstrapRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativeDirectory: r.RelativePath})
		if err != nil {
			return nil, Failure(err)
		}
		if boot != nil {
			out.Complete, out.WorkspaceID, out.RelativeDirectory = boot.Complete, boot.WorkspaceID, boot.RelativeDirectory
		}
	case client.SelfTestList:
		list, err := contract.List(ctx, workspacect.ListRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath})
		if err != nil {
			return nil, Failure(err)
		}
		if list != nil {
			out.Truncated, out.Entries = list.Truncated, append([]string(nil), list.Entries...)
		}
	case client.SelfTestSearch:
		found, err := contract.Search(ctx, workspacect.SearchRequest{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath, Pattern: r.Pattern})
		if err != nil {
			return nil, Failure(err)
		}
		if found != nil {
			out.ResultLimited, out.ScanLimited = found.ResultLimited, found.ScanLimited
			for _, m := range found.Matches {
				out.Matches = append(out.Matches, client.SelfTestMatch{Path: m.Path, Line: m.Line, Text: m.Text, Truncated: m.Truncated})
			}
		}
	default:
		return nil, errUnknown
	}
	return out, nil
}
