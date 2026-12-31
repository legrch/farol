package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	ownercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	ledgerdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/mapping"
	rootstate "github.com/legrch/farol/tests/support/publication"
	"github.com/legrch/farol/tests/support/workspacefixture"
	"golang.org/x/sys/unix"
)

// typedCalls are the calls a composed root opens on the typed contract.
func typedCalls() workspacerpc.Typed {
	typed, err := bind.TypedCalls()
	if err != nil {
		panic(err)
	}
	return typed
}

// Real root/application/contract with controlled authority and native ports.
// No Chat service, participants, native filesystem or provider is constructed.
type settingsStoreFixture struct {
	*chatComputerStore
	after func()
}

func (s *settingsStoreFixture) WithOwnerApproval(ctx context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := s.approval.Clone()
	err := inspect(accessrepo.Status{Revision: s.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
	if s.after != nil {
		s.after()
	}
	return err
}

func settingsFixture(t *testing.T) (*ComputerIngress, *settingsStoreFixture, *workspacefixture.Settings, wire.ComputerSettingsListRequest) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	a := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	store := &settingsStoreFixture{chatComputerStore: &chatComputerStore{Repository: accessrepo.New(), approval: a.Clone(), clock: clock, revision: 4}}
	native := &workspacefixture.Settings{}
	publication := wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}
	root := withClaims(&ComputerIngress{store: store, native: native, ownerID: "owner", computerID: "computer", peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}})
	publication = root.publish(publication, a, false)
	return root, store, native, wire.ComputerSettingsListRequest{Publication: publication, WorkspaceId: "work", RelativePath: "."}
}

const (
	writtenComputer = "00000000-0000-4000-8000-000000000001"
	writtenFolder   = "00000000-0000-4000-8000-000000000002"
)

type deliveryStoreFixture struct {
	value        deliverydomain.Snapshot
	reads, saves int
	saveFault    string
	beforeSave   func(deliverydomain.Change)
}

func copyDeliverySnapshot(v deliverydomain.Snapshot) deliverydomain.Snapshot {
	if v.Pending != nil {
		p := *v.Pending
		v.Pending = &p
	}
	return v
}

func (s *deliveryStoreFixture) Load(context.Context) (deliverydomain.Snapshot, error) {
	s.reads++
	return copyDeliverySnapshot(s.value), nil
}

func (s *deliveryStoreFixture) CompareAndSet(_ context.Context, c deliverydomain.Change) (deliverydomain.Saved, error) {
	s.saves++
	if s.beforeSave != nil {
		s.beforeSave(c)
	}
	if !reflect.DeepEqual(s.value, c.Expected) || s.saveFault == "before" {
		return deliverydomain.Saved{Publication: deliverydomain.NotWritten}, nil
	}
	s.value.Revision++
	s.value.Pending = c.Next
	s.value.VerificationInvalidated = s.value.VerificationInvalidated || c.InvalidateVerification
	s.value = copyDeliverySnapshot(s.value)
	if s.saveFault == "after" {
		return deliverydomain.Saved{Publication: deliverydomain.Unknown}, errors.New("lost publication")
	}
	copy := copyDeliverySnapshot(s.value)
	return deliverydomain.Saved{Publication: deliverydomain.Committed, Readback: &copy}, nil
}

// deliveryRoot is the composed delivery owner over its mutation owner. The
// folder commands reach it in process: it has no wire route of its own.
type deliveryRoot struct {
	owner     *delivery.Capability
	mutations *SettingsMutationIngress
}

// apply asks the delivery for one edit at the generation of the request's
// publication, which the delivery reads itself.
func (s deliveryRoot) apply(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (computercapability.FolderOffer, error) {
	generation, err := strconv.ParseUint(in.Publication.Generation, 10, 64)
	if err != nil {
		return computercapability.FolderOffer{}, err
	}
	return offerOf(s.owner.Apply(ctx, computercapability.FolderEdit{OperationID: operation, Generation: generation, WorkspaceID: in.WorkspaceId,
		RelativePath: in.RelativePath, BeforeSHA256: in.ExpectedSHA256, OldText: in.Edits[0].OldText, NewText: in.Edits[0].NewText}))
}

func (s deliveryRoot) observe(ctx context.Context, pending folder.Pending) (computercapability.FolderOffer, error) {
	return offerOf(s.owner.Observe(ctx, pending))
}

func (s deliveryRoot) acknowledge(ctx context.Context, receipt string, pending folder.Pending) error {
	return s.owner.Acknowledge(ctx, computercapability.FolderReceipt{ID: receipt, Pending: pending})
}

// offerOf is the offer of a call, the zero one of a refused one.
func offerOf(offer *computercapability.FolderOffer, err error) (computercapability.FolderOffer, error) {
	if err != nil {
		return computercapability.FolderOffer{}, err
	}
	return *offer, nil
}

// offered is an offer that carries an outcome and the ID to acknowledge it.
func offered(o computercapability.FolderOffer) bool { return o.Phase != "" && o.Receipt.ID != "" }

// deliveryLoadFault answers every Load with one failure.
type deliveryLoadFault struct {
	*deliveryStoreFixture
	err error
}

func (s deliveryLoadFault) Load(context.Context) (deliverydomain.Snapshot, error) {
	s.reads++
	return deliverydomain.Snapshot{}, s.err
}

// withDeliveryStore recomposes a runtime's still unused delivery owner over a
// controlled store: the fixtures have no desktop Settings responder.
func withDeliveryStore(t *testing.T, runtime *container, store repo.DeliveryStore) {
	t.Helper()
	owner, err := newSettingsDelivery(viewMutations(runtime.computer().mutations), store, runtime.computer().ingress.root)
	if err != nil {
		t.Fatal(err)
	}
	runtime.computer().settingsDelivery = owner
}

// taskSelection is the Task selection a publication record carries.
type taskSelection = publicationpeer.Selection

// writeOwner is the mutation owner of a root.
type writeOwner = ownercap.Capability

// SettingsMutationIngress is these composition tests' view of one mutation
// owner beside its root. dependencies are the owner's own.
type SettingsMutationIngress struct {
	*writeOwner
	dependencies *computercapability.MutationOwners
}

// viewMutations is the view of owner, nil for none.
func viewMutations(owner *writeOwner) *SettingsMutationIngress {
	if owner == nil {
		return nil
	}
	return &SettingsMutationIngress{writeOwner: owner, dependencies: &owner.Writes}
}

// owned is the owner under the view, nil for no view.
func (s *SettingsMutationIngress) owned() *writeOwner {
	if s == nil {
		return nil
	}
	return s.writeOwner
}

// edit makes one edit through the owner itself, in the values of a delivery.
func (s *SettingsMutationIngress) edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*state.Outcome, error) {
	edits := make([]state.TextEdit, len(in.Edits))
	for i, v := range in.Edits {
		edits[i] = state.TextEdit{OldText: v.OldText, NewText: v.NewText}
	}
	return s.owned().Edits().Execute(ctx, computercapability.EditSelection{OperationID: operation}, computercapability.EditInput{WorkspaceID: in.WorkspaceId, Authority: mapping.PublicationFromWire(in.Publication),
		Operation: state.Edit{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256, Edits: edits}})
}

func newSettingsDelivery(mutations *SettingsMutationIngress, store repo.DeliveryStore, publication computercapability.FolderPublication) (*delivery.Capability, error) {
	return mutations.owned().Delivery(store, publication)
}

// Ledger and claim-set reads and writes for the operation pins below, each
// through an operation of the ledger or of the claim set, which takes its own
// lock. A move of that state changes these helpers, not the pins.

// withClaims gives a literal root its publication service and claim set, as
// its constructor does.
func withClaims(root *ComputerIngress) *ComputerIngress {
	root.typed = typedCalls()
	if err := root.compose(); err != nil {
		panic(err)
	}
	return root
}

// rootState reads and sets the root publication state without its locks, as
// tests read its fields before it moved to the publication service.
func (s *ComputerIngress) rootState() rootstate.State { return rootstate.Of(s.root) }

// known is the root's live publication record, nil without one.
func (s *ComputerIngress) known() *publicationrules.Known { return s.rootState().Known() }

// receipt is the live record's wire receipt.
func (s *ComputerIngress) receipt() wire.ComputerAuthorityPublication {
	return mapping.PublicationToWire(s.known().Publication)
}

// task is the live record's Task selection, which tests may mutate.
func (s *ComputerIngress) task() *taskSelection { return s.known().Task.(*taskSelection) }

// publish publishes approval at a fresh fence of the root, with the Store and
// Settings revisions and the operation of receipt, and answers the
// acknowledged receipt.
func (s *ComputerIngress) publish(receipt wire.ComputerAuthorityPublication, approval authority.Approval, renewable bool) wire.ComputerAuthorityPublication {
	var selected any = &taskSelection{}
	if known := s.known(); known != nil {
		selected = known.Task
	}
	out, err := s.rootState().Publish(&s.store, publicationrules.Known{Publication: mapping.PublicationFromWire(receipt),
		Approval: approval, Task: selected, Renewable: renewable})
	if err != nil {
		panic(err)
	}
	return mapping.PublicationToWire(out)
}

// republish publishes a new record that differs from the live one as change
// makes its receipt and approval differ, under an operation of its own.
func (s *ComputerIngress) republish(change func(*wire.ComputerAuthorityPublication, *authority.Approval)) wire.ComputerAuthorityPublication {
	known := s.known()
	receipt, approval := mapping.PublicationToWire(known.Publication), known.Approval.Clone()
	receipt.PublishOperationId += "-next"
	change(&receipt, &approval)
	return s.publish(receipt, approval, known.Renewable)
}

// approve publishes approval in place of the live record's.
func (s *ComputerIngress) approve(approval authority.Approval) wire.ComputerAuthorityPublication {
	return s.republish(func(_ *wire.ComputerAuthorityPublication, a *authority.Approval) { *a = approval.Clone() })
}

// editLedgerState changes the ledger's admission state with its Gate held,
// through a view of the ledger's own.
func editLedgerState(s *SettingsMutationIngress, change func(*ledgerdomain.State)) {
	commandsLedger(s).With(func(held repo.LedgerHeld[*commandcap.Attempt]) { change(held.State()) })
}

// commandsLedger is the view of the commands' records.
func commandsLedger(s *SettingsMutationIngress) repo.Ledger[*commandcap.Attempt] {
	view, err := s.Processes()
	if err != nil {
		panic(err)
	}
	return view
}

// Actual normal NativeRuntime, native private journal and native exact-hash edit.
// The settings document, workspace consent and host terminal/drain facts are
// explicit fixtures. Real host storage/pipe are qualified separately. This is not
// an Electron/package/installed or real host retirement observation.
func nativeSettingsCall(t *testing.T, runtime *container, method, operation string, body any) *envelope.Outcome {
	t.Helper()
	methods, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	selected, exists := methods[method]
	if !exists {
		t.Fatalf("method absent: %s", method)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := selected.Handle(context.Background(), envelope.Request{OperationID: operation, Body: raw})
	if err != nil || out == nil {
		t.Fatalf("%s: %v %#v", method, err, out)
	}
	return out
}

func nativeSettingsPublication(t *testing.T, runtime *container, workspace string, generation int) wire.ComputerAuthorityPublication {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Lstat(workspace, &stat); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprint(generation)
	fence, err := runtime.computer().ingress.Deactivate(context.Background(), "deactivate-"+prefix)
	if err != nil {
		t.Fatal(err)
	}
	approval := authority.Approval{OwnerID: "owner", ComputerID: runtime.computer().ingress.computerID, Generation: uint64(generation),
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "00000000-0000-4000-8000-000000000004", Root: workspace, Access: authority.WriteAccess,
			RootIdentity: authority.RootIdentity{Device: fmt.Sprint(stat.Dev), Inode: fmt.Sprint(stat.Ino)}}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: time.UnixMilli(time.Now().Add(time.Hour).UnixMilli()).UTC()}
	publication, err := runtime.computer().ingress.Publish(context.Background(), "publish-"+prefix, publishing{withdrawn: *fence, SettingsRevision: prefix, Approval: approval})
	if err != nil {
		t.Fatal(err)
	}
	return *publication
}
