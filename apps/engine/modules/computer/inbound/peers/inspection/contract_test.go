package inspection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func contractJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// received is how the store's record of a contract selection reads: the
// contract's JSON decoded into the port record, which has no tags of its own.
func received(t *testing.T, selection []PreservedRecord) []inspection.PreservedRecord {
	t.Helper()
	var records []inspection.PreservedRecord
	if err := json.Unmarshal([]byte(contractJSON(t, selection)), &records); err != nil {
		t.Fatal(err)
	}
	return records
}

var (
	contractIdentity = mutation.Identity{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", Scope: "external-connector", ProfileID: "profile", ComputerID: "computer"}
	contractRoot     = inspection.MutationRoot{Path: "/computer", Device: 11, Inode: 12, OwnerUID: 501}
	contractRetained = []inspection.RetainedRecord{contractRecord(0), contractRecord(1)}
	contractFive     = [5]inspection.RetainedRecord{contractRecord(10), contractRecord(11), contractRecord(12), contractRecord(13), contractRecord(14)}
	contractMeta     = inspection.EmptyInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16}
)

// contractRecord gives every element distinct values, so a dropped, repeated
// or reordered element changes the JSON.
func contractRecord(i int) inspection.RetainedRecord {
	id := contractIdentity
	id.OperationID, id.TaskEpoch = fmt.Sprintf("operation-%d", i), uint64(70+i)
	return inspection.RetainedRecord{Key: fmt.Sprintf("key-%d", i), SHA256: fmt.Sprintf("sha-%d", i), Identity: id}
}

// recordingStores is a labelled port double: it records what reached the
// store (as JSON), whether the visitor was nil, and visits synchronously with
// every field set.
type recordingStores struct {
	t        *testing.T
	received []string
	nilVisit []bool
	err      error
	list     *[]inspection.RetainedRecord // preserved and owner Retained; nil selects contractRetained
}

func (s *recordingStores) retainedList() []inspection.RetainedRecord {
	if s.list != nil {
		return *s.list
	}
	return contractRetained
}

func (s *recordingStores) record(v any, nilVisit bool) {
	s.received = append(s.received, contractJSON(s.t, v))
	s.nilVisit = append(s.nilVisit, nilVisit)
}

func (s *recordingStores) InspectAccess(_ context.Context, root string, binding inspection.AccessBinding, expected [32]byte, visit func(inspection.AccessInspection) error) error {
	s.record([]any{root, binding, expected}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(inspection.AccessInspection{Binding: binding, Digest: expected, Status: inspection.AccessStatus{Revision: 2, Generation: 3, ApprovalPresent: true}})
}

func (s *recordingStores) InspectSettled(_ context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.SettledRecord, visit func(inspection.SettledInspection) error) error {
	s.record([]any{root, selection, expected}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(inspection.SettledInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: [2]inspection.RetainedRecord(contractRetained)})
}

func (s *recordingStores) InspectInterrupted(_ context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.SettledRecord, visit func(inspection.InterruptedInspection) error) error {
	s.record([]any{root, selection, expected}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(inspection.InterruptedInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: contractFive})
}

func (s *recordingStores) preserved(visit func(inspection.PreservedInspection) error) error {
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(inspection.PreservedInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: s.retainedList(), ReservedProcesses: 4})
}

func (s *recordingStores) InspectPreserved(_ context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.PreservedRecord, visit func(inspection.PreservedInspection) error) error {
	s.record([]any{root, selection, expected}, visit == nil)
	return s.preserved(visit)
}

func (s *recordingStores) InspectPreservedAfterRestart(_ context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.PreservedRecord, session string, visit func(inspection.PreservedInspection) error) error {
	s.record([]any{root, selection, expected, session}, visit == nil)
	return s.preserved(visit)
}

func (s *recordingStores) InspectClosedEmpty(_ context.Context, root inspection.MutationRoot, visit func(inspection.EmptyInspection) error) error {
	s.record([]any{root}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(contractMeta)
}

func (s *recordingStores) InspectOwner(_ context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.OwnerRecord, visit func(inspection.OwnerInspection) error) error {
	s.record([]any{root, selection, expected}, visit == nil)
	if s.err != nil || visit == nil {
		return s.err
	}
	return visit(inspection.OwnerInspection{Root: contractRoot, MutationsDevice: 13, MutationsInode: 14, LockDevice: 15, LockInode: 16, Retained: s.retainedList()})
}

func (s *recordingStores) InspectEmpty(_ context.Context, root inspection.MutationRoot) (*inspection.EmptyInspection, error) {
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
		`{"Root":` + meta + `,"Retained":` + contractJSON(t, contractFive) + `}`,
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
		`[` + rootJSON + `,` + selectionJSON + `,` + contractJSON(t, received(t, preserved)) + `]`,
		`[` + rootJSON + `,` + selectionJSON + `,` + contractJSON(t, received(t, preserved)) + `,"boot"]`,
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

func contractOtherBinding() Binding {
	b := contractBinding()
	b.Identity.OperationID, b.WorkspaceID, b.RequestDigest, b.Connector.CallID, b.Scratch.RootIdentity = "operation-2", "workspace-2", "request-2", "call-2", DirectoryIdentity{Device: "18", Inode: "19"}
	return b
}

// Retained lists keep nil, empty and every distinct element through the
// contract, and multi-element selections reach the store element by element.
func TestContractCopiesDistinctListsAndSelections(t *testing.T) {
	ctx := context.Background()
	root := Root{Path: "/computer-2", Device: 21, Inode: 22, OwnerUID: 502}
	selection := Selection{OwnerID: "owner-1", ProfileID: "profile-2", ComputerID: "computer-3"}
	meta := `{"Path":"/computer","Device":11,"Inode":12,"OwnerUID":501},"MutationsDevice":13,"MutationsInode":14,"LockDevice":15,"LockInode":16`
	three := []inspection.RetainedRecord{contractRecord(20), contractRecord(21), contractRecord(22)}
	for _, list := range [][]inspection.RetainedRecord{nil, {}, three} {
		stores := &recordingStores{t: t, list: &list}
		c := New(service.New(stores, stores))
		var preserved, owner string
		if _, err := c.InspectPreserved(ctx, InspectPreservedRequest{Root: root, Selection: selection, Visit: func(v PreservedInspection) error { preserved = contractJSON(t, v); return nil }}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.InspectOwner(ctx, InspectOwnerRequest{Root: root, Selection: selection, Visit: func(v OwnerInspection) error { owner = contractJSON(t, v); return nil }}); err != nil {
			t.Fatal(err)
		}
		retained := contractJSON(t, list)
		if want := `{"Root":` + meta + `,"Retained":` + retained + `,"ReservedProcesses":4}`; preserved != want {
			t.Fatalf("preserved list changed:\n got %s\nwant %s", preserved, want)
		}
		if want := `{"Root":` + meta + `,"Retained":` + retained + `}`; owner != want {
			t.Fatalf("owner list changed:\n got %s\nwant %s", owner, want)
		}
	}

	stores := &recordingStores{t: t}
	c := New(service.New(stores, stores))
	settled := []SettledRecord{{Key: "settled-1", SHA256: "sha-1", Binding: contractBinding()}, {Key: "settled-2", SHA256: "sha-2", Binding: contractOtherBinding()}}
	preserved := []PreservedRecord{{Key: "preserved-1", SHA256: "sha-3", OutputParent: "parent", Identity: contractBinding().Identity}, {Key: "preserved-2", SHA256: "sha-4", Identity: contractOtherBinding().Identity}}
	owner := []OwnerRecord{{Key: "owner-1", SHA256: "sha-5", Binding: contractOtherBinding()}, {Key: "owner-2", SHA256: "sha-6", Binding: contractBinding()}}
	for _, expected := range []struct {
		run  func() error
		want any
	}{
		{func() error {
			_, err := c.InspectSettled(ctx, InspectSettledRequest{Root: root, Selection: selection, Expected: settled})
			return err
		}, settled},
		{func() error {
			_, err := c.InspectSettled(ctx, InspectSettledRequest{Root: root, Selection: selection, Expected: []SettledRecord{}})
			return err
		}, []SettledRecord{}},
		{func() error {
			_, err := c.InspectPreserved(ctx, InspectPreservedRequest{Root: root, Selection: selection, Expected: preserved})
			return err
		}, received(t, preserved)},
		{func() error {
			_, err := c.InspectPreserved(ctx, InspectPreservedRequest{Root: root, Selection: selection, Expected: []PreservedRecord{}})
			return err
		}, []inspection.PreservedRecord{}},
		{func() error {
			_, err := c.InspectOwner(ctx, InspectOwnerRequest{Root: root, Selection: selection, Expected: owner})
			return err
		}, owner},
		{func() error {
			_, err := c.InspectOwner(ctx, InspectOwnerRequest{Root: root, Selection: selection, Expected: []OwnerRecord{}})
			return err
		}, []OwnerRecord{}},
	} {
		if err := expected.run(); err != nil {
			t.Fatal(err)
		}
		got := stores.received[len(stores.received)-1]
		if want := `[` + contractJSON(t, root) + `,` + contractJSON(t, selection) + `,` + contractJSON(t, expected.want) + `]`; got != want {
			t.Fatalf("selection changed:\n got %s\nwant %s", got, want)
		}
	}
	if got, want := contractJSON(t, identityDTO(identity(contractOtherBinding().Identity))), contractJSON(t, contractOtherBinding().Identity); got != want {
		t.Fatalf("identity round trip changed:\n got %s\nwant %s", got, want)
	}
}

func TestAbsentServiceReportsUnavailable(t *testing.T) {
	var missing *service.Service
	var absent *Contract
	for name, c := range map[string]*Contract{"nil contract": absent, "zero": {}, "typed nil": New(missing)} {
		if out, err := c.InspectEmpty(context.Background(), InspectEmptyRequest{}); out != nil || !errors.Is(err, service.ErrUnavailable) {
			t.Fatal(name, out, err)
		}
		if out, err := c.InspectAccess(context.Background(), InspectAccessRequest{}); out != nil || !errors.Is(err, service.ErrUnavailable) {
			t.Fatal(name, out, err)
		}
	}
}
