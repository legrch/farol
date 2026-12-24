package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

const run = "00000000-0000-4000-8000-000000000001"

// nativeDouble is a workspace whose scratch calls record their requests.
type nativeDouble struct {
	store.Workspace
	calls []string
}

func (n *nativeDouble) ReadScratch(_ context.Context, r store.ReadRequest, _ store.ScratchReadBinding) (*store.ReadResponse, error) {
	n.calls = append(n.calls, "read "+r.RelativePath)
	return &store.ReadResponse{}, nil
}
func (n *nativeDouble) ListScratch(_ context.Context, r store.ListRequest, _ store.ScratchReadBinding) (*store.ListResponse, error) {
	n.calls = append(n.calls, "list "+r.RelativePath)
	return &store.ListResponse{}, nil
}
func (n *nativeDouble) SearchScratch(_ context.Context, r store.SearchRequest, _ store.ScratchReadBinding) (*store.SearchResponse, error) {
	n.calls = append(n.calls, "search "+r.RelativePath)
	return &store.SearchResponse{}, nil
}

func TestFixtureAdaptersRefuseOtherPathsBeforeTheNative(t *testing.T) {
	native := &nativeDouble{}
	binding := store.ScratchReadBinding{RunID: run}
	leaf := mutation.ScratchPath(run)
	ctx := context.Background()
	in := func(string) store.Descriptor { return store.Descriptor{WorkspaceID: "work"} }
	search := &searchListWorkspace{list: native, search: native, workspace: "work", binding: binding}
	read := &readWorkspace{native: native, workspace: "work", binding: binding}
	refused := []error{}
	_, err := search.Search(ctx, store.SearchRequest{Workspace: in("."), RelativePath: "."})
	refused = append(refused, err)
	_, err = search.Search(ctx, store.SearchRequest{Workspace: store.Descriptor{WorkspaceID: "other"}, RelativePath: leaf})
	refused = append(refused, err)
	_, err = search.List(ctx, store.ListRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt"})
	refused = append(refused, err)
	_, err = search.Read(ctx, store.ReadRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt"})
	refused = append(refused, err)
	_, err = read.Read(ctx, store.ReadRequest{Workspace: in(leaf), RelativePath: leaf})
	refused = append(refused, err)
	_, err = read.Read(ctx, store.ReadRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt", Range: &store.Range{}})
	refused = append(refused, err)
	_, err = read.List(ctx, store.ListRequest{Workspace: in(leaf), RelativePath: leaf})
	refused = append(refused, err)
	for i, err := range refused {
		var f *workspacect.Failure
		if !errors.As(err, &f) || f.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatal(i, err)
		}
	}
	if len(native.calls) != 0 {
		t.Fatal("an adapter escaped its fixture", native.calls)
	}
	for _, call := range []func() error{
		func() error {
			_, err := search.Search(ctx, store.SearchRequest{Workspace: in(leaf), RelativePath: leaf})
			return err
		},
		func() error {
			_, err := search.Search(ctx, store.SearchRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt"})
			return err
		},
		func() error {
			_, err := search.List(ctx, store.ListRequest{Workspace: in(leaf), RelativePath: leaf})
			return err
		},
		func() error {
			_, err := read.Read(ctx, store.ReadRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt"})
			return err
		},
	} {
		if err := call(); err != nil {
			t.Fatal(err)
		}
	}
	if len(native.calls) != 4 {
		t.Fatal(native.calls)
	}
}

func TestCheckRefusesBeforeSelectingAContract(t *testing.T) {
	execution := connector.Execution{OwnerID: "owner", TaskEpoch: "1", Generation: "2"}
	selected := 0
	refuse := authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")
	w := Workspace{Execution: func() connector.Execution { return execution }, Native: struct{ store.Workspace }{},
		Select: func(context.Context, store.Workspace, peer.TaskBinding, authority.Capability, bool) (*workspacect.Contract, error) {
			selected++
			return nil, refuse
		}}
	for _, kind := range []client.SelfTestCheckKind{client.SelfTestRead, client.SelfTestList, client.SelfTestSearch} {
		if w.Bound(kind) {
			t.Fatal("unbound workspace bound", kind)
		}
		if _, err := w.Check(context.Background(), client.SelfTestCheckInput{Kind: kind}); err == nil {
			t.Fatal("unbound check made", kind)
		}
	}
	if _, err := w.Check(context.Background(), client.SelfTestCheckInput{Kind: "other"}); !errors.Is(err, errUnknown) {
		t.Fatal("unknown kind", err)
	}
	if selected != 0 {
		t.Fatal("selected without a bound workspace")
	}
	w.Native = &nativeDouble{}
	for _, kind := range []client.SelfTestCheckKind{client.SelfTestRead, client.SelfTestList, client.SelfTestSearch, client.SelfTestBootstrap, client.SelfTestCatalogue} {
		if !w.Bound(kind) {
			t.Fatal("bound workspace unbound", kind)
		}
		_, err := w.Check(context.Background(), client.SelfTestCheckInput{Kind: kind})
		var f *mutation.SelfTestFailure
		if !errors.As(err, &f) || f.Mutation != nil || f.Workspace != nil {
			t.Fatal("selection refusal", kind, err)
		}
	}
	if selected != 5 {
		t.Fatal(selected)
	}
	// An execution that does not parse is unknown, as the store's refusal for
	// a read; nothing is selected.
	execution.TaskEpoch = "01"
	for _, kind := range []client.SelfTestCheckKind{client.SelfTestRead, client.SelfTestList} {
		_, err := w.Check(context.Background(), client.SelfTestCheckInput{Kind: kind})
		var f *mutation.SelfTestFailure
		if kind == client.SelfTestRead && (!errors.As(err, &f) || f.Workspace == nil || f.Workspace.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE") || kind != client.SelfTestRead && !errors.Is(err, errUnknown) {
			t.Fatal("unparsed execution", kind, err)
		}
	}
	if selected != 5 {
		t.Fatal("selected with an unparsed execution")
	}
}
