package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

const selfTestRun = "00000000-0000-4000-8000-000000000001"

// fixtureNative is the fixture reader whose scratch calls record their requests.
type fixtureNative struct {
	calls []string
}

func (n *fixtureNative) ReadScratch(_ context.Context, r store.ReadRequest, _ store.ScratchReadBinding) (*store.ReadResponse, error) {
	n.calls = append(n.calls, "read "+r.RelativePath)
	return &store.ReadResponse{}, nil
}
func (n *fixtureNative) ListScratch(_ context.Context, r store.ListRequest, _ store.ScratchReadBinding) (*store.ListResponse, error) {
	n.calls = append(n.calls, "list "+r.RelativePath)
	return &store.ListResponse{}, nil
}
func (n *fixtureNative) SearchScratch(_ context.Context, r store.SearchRequest, _ store.ScratchReadBinding) (*store.SearchResponse, error) {
	n.calls = append(n.calls, "search "+r.RelativePath)
	return &store.SearchResponse{}, nil
}

func TestFixtureAdaptersRefuseOtherPathsBeforeTheNative(t *testing.T) {
	native := &fixtureNative{}
	binding := store.ScratchReadBinding{RunID: selfTestRun}
	leaf := mutation.ScratchPath(selfTestRun)
	ctx := context.Background()
	in := func(string) store.Descriptor { return store.Descriptor{WorkspaceID: "work"} }
	search := &fixtureScan{native: native, workspace: "work", binding: binding}
	read := &fixtureRead{native: native, workspace: "work", binding: binding}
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
	// Neither adapter measures a directory or discloses a read diagnostic.
	for _, workspace := range []store.Workspace{search, read} {
		_, err = workspace.Inspect(ctx, store.ListRequest{Workspace: in(leaf), RelativePath: leaf})
		refused = append(refused, err, workspace.AuthorizeReadDiagnostic(ctx, store.ReadRequest{Workspace: in(leaf), RelativePath: leaf}))
		_, err = workspace.BindReadDiagnostic(store.ReadRequest{Workspace: in(leaf), RelativePath: leaf}, store.ReadDiagnosticSnapshot{})
		refused = append(refused, err)
	}
	for i, err := range refused {
		// No authority refusal: the contract shows it as WORKSPACE_HELPER_FAILED.
		var f *authority.Failure
		if !errors.Is(err, errFixture) || errors.As(err, &f) {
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

func TestSelfTestRefusesBeforeItsCall(t *testing.T) {
	execution := connector.Execution{OwnerID: "owner", TaskEpoch: "1", Generation: "2"}
	selected := 0
	refuse := &mutation.SelfTestFailure{}
	var calls []capability.SelfTestCall
	w := SelfTest{Execution: func() connector.Execution { return execution }, Native: &struct{ store.Workspace }{},
		Call: func(_ context.Context, call capability.SelfTestCall) (*client.SelfTestCheck, error) {
			selected++
			calls = append(calls, call)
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
	w.Scratch = &fixtureNative{}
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
	// Each check asks for its own capability over its own workspace; only the
	// checks without the fixture see the route's.
	for i, want := range []struct {
		capability authority.Capability
		native     bool
	}{{authority.Read, false}, {authority.List, false}, {authority.Search, false}, {authority.Read, true}, {authority.Read, true}} {
		call := calls[i]
		if call.Capability != want.capability || (call.Workspace == w.Native) != want.native || call.Generation != 2 || call.Binding.OwnerID != "owner" || call.Binding.TaskEpoch != 1 {
			t.Fatal("call", i, call)
		}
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
