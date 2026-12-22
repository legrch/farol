package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

const run = "00000000-0000-4000-8000-000000000001"

// nativeDouble is a workspace whose scratch calls record their requests.
type nativeDouble struct {
	port.Workspace
	calls []string
}

func (n *nativeDouble) ReadScratch(_ context.Context, r port.ReadRequest, _ port.ScratchReadBinding) (*port.ReadResponse, error) {
	n.calls = append(n.calls, "read "+r.RelativePath)
	return &port.ReadResponse{}, nil
}
func (n *nativeDouble) ListScratch(_ context.Context, r port.ListRequest, _ port.ScratchReadBinding) (*port.ListResponse, error) {
	n.calls = append(n.calls, "list "+r.RelativePath)
	return &port.ListResponse{}, nil
}
func (n *nativeDouble) SearchScratch(_ context.Context, r port.SearchRequest, _ port.ScratchReadBinding) (*port.SearchResponse, error) {
	n.calls = append(n.calls, "search "+r.RelativePath)
	return &port.SearchResponse{}, nil
}

func TestFixtureAdaptersRefuseOtherPathsBeforeTheNative(t *testing.T) {
	native := &nativeDouble{}
	binding := port.ScratchReadBinding{RunID: run}
	leaf := mutation.ScratchPath(run)
	ctx := context.Background()
	in := func(string) port.Descriptor { return port.Descriptor{WorkspaceID: "work"} }
	search := &searchListWorkspace{list: native, search: native, workspace: "work", binding: binding}
	read := &readWorkspace{native: native, workspace: "work", binding: binding}
	refused := []error{}
	_, err := search.Search(ctx, port.SearchRequest{Workspace: in("."), RelativePath: "."})
	refused = append(refused, err)
	_, err = search.Search(ctx, port.SearchRequest{Workspace: port.Descriptor{WorkspaceID: "other"}, RelativePath: leaf})
	refused = append(refused, err)
	_, err = search.List(ctx, port.ListRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt"})
	refused = append(refused, err)
	_, err = search.Read(ctx, port.ReadRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt"})
	refused = append(refused, err)
	_, err = read.Read(ctx, port.ReadRequest{Workspace: in(leaf), RelativePath: leaf})
	refused = append(refused, err)
	_, err = read.Read(ctx, port.ReadRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt", Range: &port.Range{}})
	refused = append(refused, err)
	_, err = read.List(ctx, port.ListRequest{Workspace: in(leaf), RelativePath: leaf})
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
			_, err := search.Search(ctx, port.SearchRequest{Workspace: in(leaf), RelativePath: leaf})
			return err
		},
		func() error {
			_, err := search.Search(ctx, port.SearchRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt"})
			return err
		},
		func() error {
			_, err := search.List(ctx, port.ListRequest{Workspace: in(leaf), RelativePath: leaf})
			return err
		},
		func() error {
			_, err := read.Read(ctx, port.ReadRequest{Workspace: in(leaf), RelativePath: leaf + "/check.txt"})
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
	w := Workspace{Execution: func() connector.Execution { return execution }, Native: struct{ port.Workspace }{},
		Select: func(context.Context, port.Workspace, port.TaskBinding, authority.Capability, bool) (*workspacect.Contract, error) {
			selected++
			return nil, refuse
		}}
	for _, kind := range []port.SelfTestCheckKind{port.SelfTestRead, port.SelfTestList, port.SelfTestSearch} {
		if w.Bound(kind) {
			t.Fatal("unbound workspace bound", kind)
		}
		if _, err := w.Check(context.Background(), port.SelfTestCheckInput{Kind: kind}); err == nil {
			t.Fatal("unbound check made", kind)
		}
	}
	if _, err := w.Check(context.Background(), port.SelfTestCheckInput{Kind: "other"}); !errors.Is(err, errUnknown) {
		t.Fatal("unknown kind", err)
	}
	if selected != 0 {
		t.Fatal("selected without a bound workspace")
	}
	w.Native = &nativeDouble{}
	for _, kind := range []port.SelfTestCheckKind{port.SelfTestRead, port.SelfTestList, port.SelfTestSearch, port.SelfTestBootstrap, port.SelfTestCatalogue} {
		if !w.Bound(kind) {
			t.Fatal("bound workspace unbound", kind)
		}
		_, err := w.Check(context.Background(), port.SelfTestCheckInput{Kind: kind})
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
	for _, kind := range []port.SelfTestCheckKind{port.SelfTestRead, port.SelfTestList} {
		_, err := w.Check(context.Background(), port.SelfTestCheckInput{Kind: kind})
		var f *mutation.SelfTestFailure
		if kind == port.SelfTestRead && (!errors.As(err, &f) || f.Workspace == nil || f.Workspace.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE") || kind != port.SelfTestRead && !errors.Is(err, errUnknown) {
			t.Fatal("unparsed execution", kind, err)
		}
	}
	if selected != 5 {
		t.Fatal("selected with an unparsed execution")
	}
}
