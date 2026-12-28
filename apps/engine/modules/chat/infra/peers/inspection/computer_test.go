package inspection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/inspection"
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
	peerRetained = []computer.RetainedRecord{peerRecord(0), peerRecord(1)}
	peerFive     = [5]computer.RetainedRecord{peerRecord(10), peerRecord(11), peerRecord(12), peerRecord(13), peerRecord(14)}
	peerEmpty    = computer.EmptyInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16}
)

// peerRecord gives every element distinct values, so a dropped, repeated or
// reordered element changes the JSON.
func peerRecord(i int) computer.RetainedRecord {
	id := peerIdentity
	id.OperationID, id.TaskEpoch = fmt.Sprintf("operation-%d", i), uint64(70+i)
	return computer.RetainedRecord{Key: fmt.Sprintf("key-%d", i), SHA256: fmt.Sprintf("sha-%d", i), Identity: id}
}

// fakeContract is a labelled double of the published Computer contract. It
// records the request fields it received (as JSON), whether the visitor was
// nil and enter/exit events, and visits synchronously with every field set.
type fakeContract struct {
	t        *testing.T
	events   []string
	received []string
	nilVisit []bool
	err      error
	list     *[]computer.RetainedRecord // preserved and owner Retained; nil selects peerRetained
}

func (f *fakeContract) retainedList() []computer.RetainedRecord {
	if f.list != nil {
		return *f.list
	}
	return peerRetained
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
	if err := r.Visit(computer.InterruptedInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: peerFive}); err != nil {
		return nil, err
	}
	return &computer.InspectInterruptedResponse{}, nil
}

func (f *fakeContract) InspectPreserved(_ context.Context, r computer.InspectPreservedRequest) (*computer.InspectPreservedResponse, error) {
	defer f.enter("preserved", r.Visit == nil, r.Root, r.Selection, r.Expected, r.BeforeBootSession)()
	if f.err != nil || r.Visit == nil {
		return nil, f.err
	}
	if err := r.Visit(computer.PreservedInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: f.retainedList(), ReservedProcesses: 4}); err != nil {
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
	if err := r.Visit(computer.OwnerInspection{Root: peerRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: f.retainedList()}); err != nil {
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

func peerBinding() recovery.ComputerMutationBinding {
	return recovery.ComputerMutationBinding{Identity: recovery.ComputerMutationIdentity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 3, RelativePath: "note.md",
		Connector: recovery.ComputerConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 4, SessionID: "s", TaskID: "t", ParticipantID: "p", TurnID: "turn", CallID: "call", TaskEpoch: 5, Generation: 6, Operation: "edit"},
		Scratch:   recovery.ComputerScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: recovery.ComputerDirectoryIdentity{Device: "8", Inode: "9"}, ExpectedInventory: "inventory"}}
}

// Field names match across Chat and Computer, so equal JSON means the peer
// carried every request field out and every observed field back.
func TestPeerMapsEveryFieldBothWays(t *testing.T) {
	f := &fakeContract{t: t}
	p := &Peer{computer: f}
	ctx := context.Background()
	root := recovery.ComputerRoot{Path: "/computer", Device: 11, Inode: 12, OwnerUID: 501}
	selection := peer.ComputerSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	settled := []recovery.ComputerSettledRecord{{Key: "a", SHA256: "b", Binding: peerBinding()}}
	preserved := []recovery.ComputerPreservedRecord{{Key: "a", SHA256: "b", OutputParent: "parent", Identity: peerBinding().Identity}, {Key: "c", SHA256: "d", Identity: peerBinding().Identity}}
	owner := []recovery.ComputerOwnerRecord{{Key: "a", SHA256: "b", Binding: peerBinding()}}
	var seen []string
	see := func(v any) error { seen = append(seen, peerJSON(t, v)); return nil }
	access := recovery.ComputerAccessBinding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
	errs := []error{
		p.InspectAccess(ctx, "/computer", access, [32]byte{1, 2}, func(v recovery.ComputerAccessInspection) error { return see(v) }),
		p.InspectSettled(ctx, root, selection, settled, func(v recovery.ComputerSettledInspection) error { return see(v) }),
		p.InspectInterrupted(ctx, root, selection, settled, func(v recovery.ComputerInterruptedInspection) error { return see(v) }),
		p.InspectPreserved(ctx, root, selection, preserved, "boot", func(v recovery.ComputerPreservedInspection) error { return see(v) }),
		p.InspectClosedEmpty(ctx, root, func(v recovery.ComputerEmptyInspection) error { return see(v) }),
		p.InspectOwner(ctx, root, selection, owner, func(v recovery.ComputerOwnerInspection) error { return see(v) }),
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
		meta + `,"Retained":` + peerJSON(t, peerFive) + `}`,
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
	err := p.InspectAccess(ctx, "/computer", recovery.ComputerAccessBinding{}, [32]byte{1}, func(recovery.ComputerAccessInspection) error {
		return p.InspectSettled(ctx, recovery.ComputerRoot{}, peer.ComputerSelection{}, nil, func(recovery.ComputerSettledInspection) error {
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
	root, selection := recovery.ComputerRoot{}, peer.ComputerSelection{}
	_ = p.InspectAccess(ctx, "", recovery.ComputerAccessBinding{}, [32]byte{}, nil)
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
	if err := p.InspectSettled(ctx, root, selection, nil, func(recovery.ComputerSettledInspection) error { return nil }); err != stored {
		t.Fatal(err)
	}
	if v, err := p.InspectEmpty(ctx, root); v != nil || err != stored {
		t.Fatal(v, err)
	}
	f.err = nil
	visitor := errors.New("visitor refused")
	if err := p.InspectOwner(ctx, root, selection, nil, func(recovery.ComputerOwnerInspection) error { return visitor }); err != visitor {
		t.Fatal(err)
	}
	if err := New(nil).InspectAccess(ctx, "", recovery.ComputerAccessBinding{}, [32]byte{}, func(recovery.ComputerAccessInspection) error { return nil }); err == nil {
		t.Fatal("missing contract inspected")
	}
}

func peerOtherBinding() recovery.ComputerMutationBinding {
	b := peerBinding()
	b.Identity.OperationID, b.WorkspaceID, b.RequestDigest, b.Connector.CallID, b.Scratch.RootIdentity = "operation-2", "workspace-2", "request-2", "call-2", recovery.ComputerDirectoryIdentity{Device: "18", Inode: "19"}
	return b
}

// Retained lists keep nil, empty and every distinct element through the peer,
// and multi-element selections reach the contract element by element.
func TestPeerCopiesDistinctListsAndSelections(t *testing.T) {
	ctx := context.Background()
	root := recovery.ComputerRoot{Path: "/computer-2", Device: 21, Inode: 22, OwnerUID: 502}
	selection := peer.ComputerSelection{OwnerID: "owner-1", ProfileID: "profile-2", ComputerID: "computer-3"}
	meta := `{"Root":{"Path":"/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16`
	three := []computer.RetainedRecord{peerRecord(20), peerRecord(21), peerRecord(22)}
	for _, list := range [][]computer.RetainedRecord{nil, {}, three} {
		p := &Peer{computer: &fakeContract{t: t, list: &list}}
		var preserved, owner string
		if err := p.InspectPreserved(ctx, root, selection, nil, "", func(v recovery.ComputerPreservedInspection) error { preserved = peerJSON(t, v); return nil }); err != nil {
			t.Fatal(err)
		}
		if err := p.InspectOwner(ctx, root, selection, nil, func(v recovery.ComputerOwnerInspection) error { owner = peerJSON(t, v); return nil }); err != nil {
			t.Fatal(err)
		}
		retained := peerJSON(t, list)
		if want := meta + `,"Retained":` + retained + `,"ReservedProcesses":4}`; preserved != want {
			t.Fatalf("preserved list changed:\n got %s\nwant %s", preserved, want)
		}
		if want := meta + `,"Retained":` + retained + `}`; owner != want {
			t.Fatalf("owner list changed:\n got %s\nwant %s", owner, want)
		}
	}

	f := &fakeContract{t: t}
	p := &Peer{computer: f}
	settled := []recovery.ComputerSettledRecord{{Key: "settled-1", SHA256: "sha-1", Binding: peerBinding()}, {Key: "settled-2", SHA256: "sha-2", Binding: peerOtherBinding()}}
	preserved := []recovery.ComputerPreservedRecord{{Key: "preserved-1", SHA256: "sha-3", OutputParent: "parent", Identity: peerBinding().Identity}, {Key: "preserved-2", SHA256: "sha-4", Identity: peerOtherBinding().Identity}}
	owner := []recovery.ComputerOwnerRecord{{Key: "owner-1", SHA256: "sha-5", Binding: peerOtherBinding()}, {Key: "owner-2", SHA256: "sha-6", Binding: peerBinding()}}
	for _, expected := range []struct {
		run    func() error
		want   any
		suffix string // the preserved request also carries the before-boot session
	}{
		{func() error { return p.InspectSettled(ctx, root, selection, settled, nil) }, settled, `]`},
		{func() error {
			return p.InspectInterrupted(ctx, root, selection, []recovery.ComputerSettledRecord{}, nil)
		}, []recovery.ComputerSettledRecord{}, `]`},
		{func() error { return p.InspectPreserved(ctx, root, selection, preserved, "", nil) }, preserved, `,""]`},
		{func() error {
			return p.InspectPreserved(ctx, root, selection, []recovery.ComputerPreservedRecord{}, "", nil)
		}, []recovery.ComputerPreservedRecord{}, `,""]`},
		{func() error { return p.InspectOwner(ctx, root, selection, owner, nil) }, owner, `]`},
		{func() error { return p.InspectOwner(ctx, root, selection, []recovery.ComputerOwnerRecord{}, nil) }, []recovery.ComputerOwnerRecord{}, `]`},
	} {
		if err := expected.run(); err != nil {
			t.Fatal(err)
		}
		got := f.received[len(f.received)-1]
		if want := `[` + peerJSON(t, root) + `,` + peerJSON(t, selection) + `,` + peerJSON(t, expected.want) + expected.suffix; got != want {
			t.Fatalf("selection changed:\n got %s\nwant %s", got, want)
		}
	}
	if got, want := peerJSON(t, chatIdentity(computerIdentity(peerOtherBinding().Identity))), peerJSON(t, peerOtherBinding().Identity); got != want {
		t.Fatalf("identity round trip changed:\n got %s\nwant %s", got, want)
	}
}
