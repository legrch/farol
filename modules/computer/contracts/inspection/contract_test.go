package inspection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	service "github.com/legrch/farol/modules/computer/app/services/inspection"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

func contractJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

var (
	contractIdentity = mutation.Identity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}
	contractRoot     = port.ClosedMutationRoot{Path: "/computer", Device: 11, Inode: 12, OwnerUID: 501}
	contractRetained = []port.ClosedRetainedRecord{{Key: "a", SHA256: "b", Identity: contractIdentity}, {Key: "c", SHA256: "d", Identity: contractIdentity}}
	contractMeta     = port.ClosedEmptyInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16}
)

// recordingStores is a labelled port double: it records what reached the
// store (as JSON), whether the visitor was nil, and visits synchronously with
// every field set.
type recordingStores struct {
	t        *testing.T
	received []string
	nilVisit []bool
	err      error
}

func (s *recordingStores) record(v any, nilVisit bool) {
	s.received = append(s.received, contractJSON(s.t, v))
	s.nilVisit = append(s.nilVisit, nilVisit)
}

func (s *recordingStores) InspectAccess(_ context.Context, root string, binding port.ClosedAccessBinding, expected [32]byte, visit func(port.ClosedAccessInspection) error) error {
	s.record([]any{root, binding, expected}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(port.ClosedAccessInspection{Binding: binding, Digest: expected, Status: port.ClosedAccessStatus{Revision: 2, Generation: 3, ApprovalPresent: true}})
}

func (s *recordingStores) InspectSettled(_ context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedSettledRecord, visit func(port.ClosedSettledInspection) error) error {
	s.record([]any{root, selection, expected}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(port.ClosedSettledInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [2]port.ClosedRetainedRecord(contractRetained)})
}

func (s *recordingStores) InspectInterrupted(_ context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedSettledRecord, visit func(port.ClosedInterruptedInspection) error) error {
	s.record([]any{root, selection, expected}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(port.ClosedInterruptedInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [5]port.ClosedRetainedRecord{contractRetained[0], contractRetained[1], contractRetained[0], contractRetained[1], contractRetained[0]}})
}

func (s *recordingStores) preserved(visit func(port.ClosedPreservedInspection) error) error {
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(port.ClosedPreservedInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: contractRetained, ReservedProcesses: 4})
}

func (s *recordingStores) InspectPreserved(_ context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedPreservedRecord, visit func(port.ClosedPreservedInspection) error) error {
	s.record([]any{root, selection, expected}, visit == nil)
	return s.preserved(visit)
}

func (s *recordingStores) InspectPreservedAfterRestart(_ context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedPreservedRecord, session string, visit func(port.ClosedPreservedInspection) error) error {
	s.record([]any{root, selection, expected, session}, visit == nil)
	return s.preserved(visit)
}

func (s *recordingStores) InspectClosedEmpty(_ context.Context, root port.ClosedMutationRoot, visit func(port.ClosedEmptyInspection) error) error {
	s.record([]any{root}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(contractMeta)
}

func (s *recordingStores) InspectOwner(_ context.Context, root port.ClosedMutationRoot, selection port.ClosedMutationSelection, expected []port.ClosedOwnerRecord, visit func(port.ClosedOwnerInspection) error) error {
	s.record([]any{root, selection, expected}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(port.ClosedOwnerInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: contractRetained})
}

func (s *recordingStores) InspectEmpty(_ context.Context, root port.ClosedMutationRoot) (*port.ClosedEmptyInspection, error) {
	s.record([]any{root}, false)
	if s.err != nil {
		return nil, s.err
	}
	v := contractMeta
	return &v, nil
}

func contractBinding() Binding {
	return Binding{Identity: Identity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 3, RelativePath: "note.md",
		Connector: ConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 4, SessionID: "s", TaskID: "t", ParticipantID: "p", TurnID: "turn", CallID: "call", TaskEpoch: 5, Generation: 6, Operation: "edit"},
		Scratch:   ScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: DirectoryIdentity{Device: "8", Inode: "9"}, ExpectedInventory: "inventory"}}
}

// Every request field reaches the store and every observed field reaches the
// visitor: field names match across layers, so equal JSON means nothing is lost.
func TestContractMapsEveryFieldBothWays(t *testing.T) {
	stores := &recordingStores{t: t}
	c := New(service.New(stores, stores))
	ctx := context.Background()
	root := Root{Path: "/computer", Device: 11, Inode: 12, OwnerUID: 501}
	selection := Selection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	settled := []SettledRecord{{Key: "a", SHA256: "b", Binding: contractBinding()}}
	preserved := []PreservedRecord{{Key: "a", SHA256: "b", OutputParent: "parent", Identity: contractBinding().Identity}, {Key: "c", SHA256: "d", Identity: contractBinding().Identity}}
	owner := []OwnerRecord{{Key: "a", SHA256: "b", Binding: contractBinding()}}
	var seen []string
	see := func(v any) error { seen = append(seen, contractJSON(t, v)); return nil }
	steps := []func() error{
		func() error {
			_, err := c.InspectAccess(ctx, InspectAccessRequest{Root: "/computer", Binding: AccessBinding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, Expected: [32]byte{1, 2}, Visit: func(v AccessInspection) error { return see(v) }})
			return err
		},
		func() error {
			_, err := c.InspectSettled(ctx, InspectSettledRequest{Root: root, Selection: selection, Expected: settled, Visit: func(v SettledInspection) error { return see(v) }})
			return err
		},
		func() error {
			_, err := c.InspectInterrupted(ctx, InspectInterruptedRequest{Root: root, Selection: selection, Expected: settled, Visit: func(v InterruptedInspection) error { return see(v) }})
			return err
		},
		func() error {
			_, err := c.InspectPreserved(ctx, InspectPreservedRequest{Root: root, Selection: selection, Expected: preserved, Visit: func(v PreservedInspection) error { return see(v) }})
			return err
		},
		func() error {
			_, err := c.InspectPreserved(ctx, InspectPreservedRequest{Root: root, Selection: selection, Expected: preserved, BeforeBootSession: "boot", Visit: func(v PreservedInspection) error { return see(v) }})
			return err
		},
		func() error {
			_, err := c.InspectClosedEmpty(ctx, InspectClosedEmptyRequest{Root: root, Visit: func(v EmptyInspection) error { return see(v) }})
			return err
		},
		func() error {
			_, err := c.InspectOwner(ctx, InspectOwnerRequest{Root: root, Selection: selection, Expected: owner, Visit: func(v OwnerInspection) error { return see(v) }})
			return err
		},
		func() error {
			r, err := c.InspectEmpty(ctx, InspectEmptyRequest{Root: root})
			if err == nil {
				err = see(r.Inspection)
			}
			return err
		},
	}
	for i, step := range steps {
		if err := step(); err != nil || len(seen) != i+1 {
			t.Fatal("operation did not visit synchronously", i, err)
		}
	}
	retained := contractJSON(t, contractRetained)
	meta := `{"Path":"/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16`
	wantSeen := []string{
		`{"Binding":{"ProfileID":"profile","OwnerID":"owner","ComputerID":"computer"},"Digest":` + contractJSON(t, [32]byte{1, 2}) + `,"Status":{"Revision":2,"Generation":3,"ApprovalPresent":true}}`,
		`{"Root":` + meta + `,"Retained":` + retained + `}`,
		`{"Root":` + meta + `,"Retained":` + contractJSON(t, []port.ClosedRetainedRecord{contractRetained[0], contractRetained[1], contractRetained[0], contractRetained[1], contractRetained[0]}) + `}`,
		`{"Root":` + meta + `,"Retained":` + retained + `,"ReservedProcesses":4}`,
		`{"Root":` + meta + `,"Retained":` + retained + `,"ReservedProcesses":4}`,
		`{"Root":` + meta + `}`,
		`{"Root":` + meta + `,"Retained":` + retained + `}`,
		`{"Root":` + meta + `}`,
	}
	for i := range wantSeen {
		if seen[i] != wantSeen[i] {
			t.Fatalf("visitor %d lost a field:\n got %s\nwant %s", i, seen[i], wantSeen[i])
		}
	}
	rootJSON, selectionJSON := contractJSON(t, root), contractJSON(t, selection)
	wantReceived := []string{
		`["/computer",{"ProfileID":"profile","OwnerID":"owner","ComputerID":"computer"},` + contractJSON(t, [32]byte{1, 2}) + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + contractJSON(t, settled) + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + contractJSON(t, settled) + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + contractJSON(t, preserved) + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + contractJSON(t, preserved) + `,"boot"]`,
		`[` + rootJSON + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + contractJSON(t, owner) + `]`,
		`[` + rootJSON + `]`,
	}
	for i := range wantReceived {
		if stores.received[i] != wantReceived[i] || stores.nilVisit[i] {
			t.Fatalf("request %d lost a field:\n got %s\nwant %s", i, stores.received[i], wantReceived[i])
		}
	}
}

// A nil visitor and a nil selection reach the store as nil, so each store keeps
// its own refusal; store and visitor errors return unchanged.
func TestContractKeepsNilAndErrorsUnchanged(t *testing.T) {
	stores := &recordingStores{t: t}
	c := New(service.New(stores, stores))
	ctx := context.Background()
	c.InspectAccess(ctx, InspectAccessRequest{})
	c.InspectSettled(ctx, InspectSettledRequest{})
	c.InspectInterrupted(ctx, InspectInterruptedRequest{})
	c.InspectPreserved(ctx, InspectPreservedRequest{})
	c.InspectClosedEmpty(ctx, InspectClosedEmptyRequest{})
	c.InspectOwner(ctx, InspectOwnerRequest{})
	for i, nilVisit := range stores.nilVisit {
		if !nilVisit {
			t.Fatal("nil visitor became non-nil", i)
		}
	}
	for _, i := range []int{1, 2, 3, 5} {
		if !strings.HasSuffix(stores.received[i], ",null]") {
			t.Fatal("nil selection became non-nil", stores.received[i])
		}
	}
	stored := errors.New("store refused")
	stores.err = stored
	if _, err := c.InspectSettled(ctx, InspectSettledRequest{Visit: func(SettledInspection) error { return nil }}); err != stored {
		t.Fatal(err)
	}
	if r, err := c.InspectEmpty(ctx, InspectEmptyRequest{}); r != nil || err != stored {
		t.Fatal(err)
	}
	stores.err = nil
	visitor := errors.New("visitor refused")
	if _, err := c.InspectOwner(ctx, InspectOwnerRequest{Visit: func(OwnerInspection) error { return visitor }}); err != visitor {
		t.Fatal(err)
	}
	var nilContract *Contract
	if _, err := nilContract.InspectAccess(ctx, InspectAccessRequest{}); err != service.ErrUnavailable {
		t.Fatal(err)
	}
}
