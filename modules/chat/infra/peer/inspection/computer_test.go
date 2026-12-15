package inspection

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	chatport "github.com/legrch/farol/modules/chat/app/port"
	computer "github.com/legrch/farol/modules/computer/contracts/inspection"
)

func peerJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

var (
	peerIdentity = computer.Identity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}
	peerRoot     = computer.Root{Path: "/computer", Device: 11, Inode: 12, OwnerUID: 501}
	peerRetained = []computer.RetainedRecord{{Key: "a", SHA256: "b", Identity: peerIdentity}, {Key: "c", SHA256: "d", Identity: peerIdentity}}
	peerEmpty    = computer.EmptyInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16}
)

// fakeContract is a labelled double of the published Computer contract. It
// records the request fields it received (as JSON), whether the visitor was
// nil and enter/exit events, and visits synchronously with every field set.
type fakeContract struct {
	t        *testing.T
	events   []string
	received []string
	nilVisit []bool
	err      error
}

func (f *fakeContract) enter(name string, visitNil bool, fields ...any) func() {
	f.events = append(f.events, name+":enter")
	f.received = append(f.received, peerJSON(f.t, fields))
	f.nilVisit = append(f.nilVisit, visitNil)
	return func() { f.events = append(f.events, name+":exit") }
}

func (f *fakeContract) InspectAccess(_ context.Context, r computer.InspectAccessRequest) (*computer.InspectAccessResponse, error) {
	defer f.enter("access", r.Visit == nil, r.Root, r.Binding, r.Expected)()
	if f.err != nil || r.Visit == nil {
		return nil, f.err
	}
	if err := r.Visit(computer.AccessInspection{Binding: r.Binding, Digest: r.Expected, Status: computer.AccessStatus{Revision: 2, Generation: 3, ApprovalPresent: true}}); err != nil {
		return nil, err
	}
	return &computer.InspectAccessResponse{}, nil
}

func (f *fakeContract) InspectSettled(_ context.Context, r computer.InspectSettledRequest) (*computer.InspectSettledResponse, error) {
	defer f.enter("settled", r.Visit == nil, r.Root, r.Selection, r.Expected)()
	if f.err != nil || r.Visit == nil {
		return nil, f.err
	}
	if err := r.Visit(computer.SettledInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [2]computer.RetainedRecord(peerRetained)}); err != nil {
		return nil, err
	}
	return &computer.InspectSettledResponse{}, nil
}

func (f *fakeContract) InspectInterrupted(_ context.Context, r computer.InspectInterruptedRequest) (*computer.InspectInterruptedResponse, error) {
	defer f.enter("interrupted", r.Visit == nil, r.Root, r.Selection, r.Expected)()
	if f.err != nil || r.Visit == nil {
		return nil, f.err
	}
	if err := r.Visit(computer.InterruptedInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [5]computer.RetainedRecord{peerRetained[0], peerRetained[1], peerRetained[0], peerRetained[1], peerRetained[0]}}); err != nil {
		return nil, err
	}
	return &computer.InspectInterruptedResponse{}, nil
}

func (f *fakeContract) InspectPreserved(_ context.Context, r computer.InspectPreservedRequest) (*computer.InspectPreservedResponse, error) {
	defer f.enter("preserved", r.Visit == nil, r.Root, r.Selection, r.Expected, r.BeforeBootSession)()
	if f.err != nil || r.Visit == nil {
		return nil, f.err
	}
	if err := r.Visit(computer.PreservedInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: peerRetained, ReservedProcesses: 4}); err != nil {
		return nil, err
	}
	return &computer.InspectPreservedResponse{}, nil
}

func (f *fakeContract) InspectClosedEmpty(_ context.Context, r computer.InspectClosedEmptyRequest) (*computer.InspectClosedEmptyResponse, error) {
	defer f.enter("closed-empty", r.Visit == nil, r.Root)()
	if f.err != nil || r.Visit == nil {
		return nil, f.err
	}
	if err := r.Visit(peerEmpty); err != nil {
		return nil, err
	}
	return &computer.InspectClosedEmptyResponse{}, nil
}

func (f *fakeContract) InspectOwner(_ context.Context, r computer.InspectOwnerRequest) (*computer.InspectOwnerResponse, error) {
	defer f.enter("owner", r.Visit == nil, r.Root, r.Selection, r.Expected)()
	if f.err != nil || r.Visit == nil {
		return nil, f.err
	}
	if err := r.Visit(computer.OwnerInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: peerRetained}); err != nil {
		return nil, err
	}
	return &computer.InspectOwnerResponse{}, nil
}

func (f *fakeContract) InspectEmpty(_ context.Context, r computer.InspectEmptyRequest) (*computer.InspectEmptyResponse, error) {
	defer f.enter("empty", false, r.Root)()
	if f.err != nil {
		return nil, f.err
	}
	return &computer.InspectEmptyResponse{Inspection: peerEmpty}, nil
}

func peerBinding() chatport.ComputerMutationBinding {
	return chatport.ComputerMutationBinding{Identity: chatport.ComputerMutationIdentity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 3, RelativePath: "note.md",
		Connector: chatport.ComputerConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 4, SessionID: "s", TaskID: "t", ParticipantID: "p", TurnID: "turn", CallID: "call", TaskEpoch: 5, Generation: 6, Operation: "edit"},
		Scratch:   chatport.ComputerScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: chatport.ComputerDirectoryIdentity{Device: "8", Inode: "9"}, ExpectedInventory: "inventory"}}
}

// Field names match across Chat and Computer, so equal JSON means the peer
// carried every request field out and every observed field back.
func TestPeerMapsEveryFieldBothWays(t *testing.T) {
	f := &fakeContract{t: t}
	p := &Peer{computer: f}
	ctx := context.Background()
	root := chatport.ComputerRoot{Path: "/computer", Device: 11, Inode: 12, OwnerUID: 501}
	selection := chatport.ComputerSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	settled := []chatport.ComputerSettledRecord{{Key: "a", SHA256: "b", Binding: peerBinding()}}
	preserved := []chatport.ComputerPreservedRecord{{Key: "a", SHA256: "b", OutputParent: "parent", Identity: peerBinding().Identity}, {Key: "c", SHA256: "d", Identity: peerBinding().Identity}}
	owner := []chatport.ComputerOwnerRecord{{Key: "a", SHA256: "b", Binding: peerBinding()}}
	var seen []string
	see := func(v any) error { seen = append(seen, peerJSON(t, v)); return nil }
	access := chatport.ComputerAccessBinding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
	errs := []error{
		p.InspectAccess(ctx, "/computer", access, [32]byte{1, 2}, func(v chatport.ComputerAccessInspection) error { return see(v) }),
		p.InspectSettled(ctx, root, selection, settled, func(v chatport.ComputerSettledInspection) error { return see(v) }),
		p.InspectInterrupted(ctx, root, selection, settled, func(v chatport.ComputerInterruptedInspection) error { return see(v) }),
		p.InspectPreserved(ctx, root, selection, preserved, "boot", func(v chatport.ComputerPreservedInspection) error { return see(v) }),
		p.InspectClosedEmpty(ctx, root, func(v chatport.ComputerEmptyInspection) error { return see(v) }),
		p.InspectOwner(ctx, root, selection, owner, func(v chatport.ComputerOwnerInspection) error { return see(v) }),
	}
	empty, err := p.InspectEmpty(ctx, root)
	errs = append(errs, err, see(empty))
	for i, err := range errs {
		if err != nil {
			t.Fatal(i, err)
		}
	}
	retained := peerJSON(t, peerRetained)
	meta := `{"Root":{"Path":"/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16`
	wantSeen := []string{
		`{"Binding":{"ProfileID":"profile","OwnerID":"owner","ComputerID":"computer"},"Digest":` + peerJSON(t, [32]byte{1, 2}) + `,"Status":{"Revision":2,"Generation":3,"ApprovalPresent":true}}`,
		meta + `,"Retained":` + retained + `}`,
		meta + `,"Retained":` + peerJSON(t, []computer.RetainedRecord{peerRetained[0], peerRetained[1], peerRetained[0], peerRetained[1], peerRetained[0]}) + `}`,
		meta + `,"Retained":` + retained + `,"ReservedProcesses":4}`,
		meta + `}`,
		meta + `,"Retained":` + retained + `}`,
		meta + `}`,
	}
	if !reflect.DeepEqual(seen, wantSeen) {
		t.Fatalf("observation lost a field:\n got %q\nwant %q", seen, wantSeen)
	}
	rootJSON, selectionJSON := peerJSON(t, root), peerJSON(t, selection)
	wantReceived := []string{
		`["/computer",` + peerJSON(t, access) + `,` + peerJSON(t, [32]byte{1, 2}) + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + peerJSON(t, settled) + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + peerJSON(t, settled) + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + peerJSON(t, preserved) + `,"boot"]`,
		`[` + rootJSON + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + peerJSON(t, owner) + `]`,
		`[` + rootJSON + `]`,
	}
	if !reflect.DeepEqual(f.received, wantReceived) {
		t.Fatalf("request lost a field:\n got %q\nwant %q", f.received, wantReceived)
	}
}

// Lock-order witness at the seam: a mutation inspection called from the access
// visitor runs entirely inside the access call, and the caller's visitor runs
// inside both, before either returns.
func TestPeerKeepsVisitorsSynchronousAndNested(t *testing.T) {
	f := &fakeContract{t: t}
	p := &Peer{computer: f}
	ctx := context.Background()
	err := p.InspectAccess(ctx, "/computer", chatport.ComputerAccessBinding{}, [32]byte{1}, func(chatport.ComputerAccessInspection) error {
		return p.InspectSettled(ctx, chatport.ComputerRoot{}, chatport.ComputerSelection{}, nil, func(chatport.ComputerSettledInspection) error {
			f.events = append(f.events, "visit")
			return nil
		})
	})
	if want := []string{"access:enter", "settled:enter", "visit", "settled:exit", "access:exit"}; err != nil || !reflect.DeepEqual(f.events, want) {
		t.Fatal(err, f.events)
	}
}

// A nil visitor and a nil selection stay nil so Computer keeps its own refusal;
// contract and visitor errors return unchanged.
func TestPeerKeepsNilAndErrorsUnchanged(t *testing.T) {
	f := &fakeContract{t: t}
	p := &Peer{computer: f}
	ctx := context.Background()
	root, selection := chatport.ComputerRoot{}, chatport.ComputerSelection{}
	_ = p.InspectAccess(ctx, "", chatport.ComputerAccessBinding{}, [32]byte{}, nil)
	_ = p.InspectSettled(ctx, root, selection, nil, nil)
	_ = p.InspectInterrupted(ctx, root, selection, nil, nil)
	_ = p.InspectPreserved(ctx, root, selection, nil, "", nil)
	_ = p.InspectClosedEmpty(ctx, root, nil)
	_ = p.InspectOwner(ctx, root, selection, nil, nil)
	for i, nilVisit := range f.nilVisit {
		if !nilVisit {
			t.Fatal("nil visitor became non-nil", i)
		}
	}
	for _, i := range []int{1, 2, 5} {
		if got := f.received[i]; !strings.HasSuffix(got, ",null]") {
			t.Fatal("nil selection became non-nil", got)
		}
	}
	if got := f.received[3]; !strings.HasSuffix(got, `,null,""]`) {
		t.Fatal("nil preserved selection became non-nil", got)
	}
	stored := errors.New("contract refused")
	f.err = stored
	if err := p.InspectSettled(ctx, root, selection, nil, func(chatport.ComputerSettledInspection) error { return nil }); err != stored {
		t.Fatal(err)
	}
	if v, err := p.InspectEmpty(ctx, root); v != nil || err != stored {
		t.Fatal(v, err)
	}
	f.err = nil
	visitor := errors.New("visitor refused")
	if err := p.InspectOwner(ctx, root, selection, nil, func(chatport.ComputerOwnerInspection) error { return visitor }); err != visitor {
		t.Fatal(err)
	}
	if err := New(nil).InspectAccess(ctx, "", chatport.ComputerAccessBinding{}, [32]byte{}, func(chatport.ComputerAccessInspection) error { return nil }); err == nil {
		t.Fatal("missing contract inspected")
	}
}
