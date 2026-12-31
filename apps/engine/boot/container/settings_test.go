package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	chatinspection "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	hostcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	ownercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	ledgerdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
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

// checkedDocument approves reading one verified folder.
func checkedDocument(t *testing.T) *document.Object {
	t.Helper()
	first, err := document.Default(writtenComputer)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(text string) any {
		value, err := document.Decode([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	build := strings.Repeat("c", 64)
	folder := decode(`{"workspaceId":"` + writtenFolder + `","root":"/a","label":"A","access":"read","excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"},"accessCheck":{"buildId":"` + build +
		`","computerGeneration":1,"verifiedAt":"2026-10-04T09:00:00.000Z","rootIdentity":{"device":"1","inode":"2"}}}`)
	proof := decode(`{"profile":"readonly-computer/1","configRevision":1,"workspaceId":"` + writtenFolder +
		`","runtimeGeneration":"r","buildId":"` + build + `","protocol":"p","verifiedAt":"2026-10-04T09:00:00.000Z"}`)
	d, err := document.Parse(first.With("computer.workspaces", []any{folder}).With("setup.computer.configured", true).
		With("setup.computer.reachable", "reachable").With("setup.computer.verified", proof))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// writtenRoot is a private directory and a composed ingress of the computer the
// documents name, over a real access Store.
func writtenRoot(t *testing.T) (*ComputerIngress, *accessrepo.Store, func(string) string, *chatComputerFixture) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory := func(name string) string {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	store, err := accessrepo.Create(directory("computer"), accessrepo.Binding{ProfileID: "profile", OwnerID: "owner-desktop", ComputerID: writtenComputer}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	chat := newChatComputerFixture(t)
	ingress, err := newComputerIngress(store, chat.service, &workspacefixture.Workspace{}, wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, "owner-desktop", writtenComputer)
	if err != nil {
		t.Fatal(err)
	}
	return ingress, store, directory, chat
}

// unconnected is the owner of the authority over a connector that neither runs
// nor starts.
var unconnected = lateReservation{reservationcap.New(reservationcap.Dependencies{Starts: idleConnector{}})}

type idleConnector struct{ capability.AuthorityStarts }

func (idleConnector) State() connector.Process { return connector.Process{} }

// The composed writer's withdrawal lets the admission under way finish: while
// the effects gate is held, a publication of the settings leaves the fence
// where it is.
func TestStartedDocumentWithdrawalWaitsForTheAdmission(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	runtime := &container{computers: computerOwners{connector: &Connector{}}}
	runtime.computer().ingress, runtime.computer().store, runtime.computer().reserving = ingress, store, unconnected
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	if err := runtime.startDocument(ctx, area, directory("state")); err != nil {
		t.Fatal(err)
	}
	publish := func(operation string) {
		out, err := settingsMethods(t, runtime.computer().settings, runtime.computer().settingsClaim)["computer.settings.document.publish"].Handle(ctx, envelope.Request{OperationID: operation, Body: json.RawMessage(`{}`)})
		if err != nil || out == nil || out.Status != "ok" || !strings.Contains(string(out.Data), `"status":"done"`) {
			t.Error("publication", out, err)
		}
	}
	publish("first-publication")
	fence := ingress.rootState().Revision()
	done := make(chan struct{})
	ingress.held.Effects.Lock()
	go func() {
		defer close(done)
		publish("crossing-publication")
	}()
	select {
	case <-done:
		t.Error("published while the gate was held")
	case <-time.After(100 * time.Millisecond):
	}
	held := ingress.rootState().Revision()
	ingress.held.Effects.Unlock()
	<-done
	if held != fence || ingress.rootState().Revision() == fence {
		t.Fatal("withdrawn across the admission", fence, held)
	}
}

// A Quit still writes the settings after the root closed: the document spends its
// operation IDs in a set of its own.
func TestTheSettingsAreServedAfterTheRootClosed(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	runtime := &container{computers: computerOwners{connector: &Connector{}}}
	runtime.computer().ingress, runtime.computer().store, runtime.computer().reserving = ingress, store, unconnected
	runtime.computer().desktopFacts = hostcap.New(nil)
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	if err := runtime.startDocument(ctx, area, directory("state")); err != nil {
		t.Fatal(err)
	}
	ingress.root.Poison()
	if ingress.claim("root") == nil {
		t.Fatal("the closed root still claims")
	}
	methods := settingsMethods(t, runtime.computer().settings, runtime.computer().settingsClaim)
	for method, body := range map[string]string{
		"change":  `{"kind":"visitStep","now":"","input":"{\"step\":\"chatgpt\"}"}`,
		"publish": `{}`,
	} {
		request := envelope.Request{OperationID: "quit-" + method, Body: json.RawMessage(body)}
		out, err := methods["computer.settings.document."+method].Handle(ctx, request)
		var answer wire.SettingsDocumentAnswer
		if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &answer) != nil || answer.State.Document == nil || method == "change" && answer.Status != "done" {
			t.Fatal(method, out, err)
		}
		if out, err := methods["computer.settings.document."+method].Handle(ctx, request); err != nil || out.Code != "settings_document_repeated" {
			t.Fatal("repeated", method, out, err)
		}
	}
	if shown := shownState(t, methods); shown.Document == nil {
		t.Fatal(shown)
	}
}

// settingsMethods are the settings methods over owner as boot opens them.
func settingsMethods(t *testing.T, owner *settingscap.Capability, claim func(string) error) map[string]envelope.Method {
	t.Helper()
	methods, err := invocation.Open(bind.Settings(owner, claim))
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

// shownState is what the window is shown now.
func shownState(t *testing.T, methods map[string]envelope.Method) wire.SettingsDocumentState {
	t.Helper()
	body := fmt.Sprintf(`{"after":"0","deadlineMillis":"%d"}`, time.Now().Add(time.Second).UnixMilli())
	out, err := methods["computer.settings.document.next"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(body)})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	var state wire.SettingsDocumentState
	if err := json.Unmarshal(out.Data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

// An established profile whose document is gone is not a first run: nothing is
// written or published, at this start or the next.
func TestAnEstablishedProfileWithoutItsDocumentIsNotGivenADefault(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	state := directory("state")
	files, err := settingsrepo.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Save(checkedDocument(t), repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	start := func() *container {
		t.Helper()
		runtime := &container{computers: computerOwners{connector: &Connector{}}}
		runtime.computer().ingress, runtime.computer().store, runtime.computer().reserving = ingress, store, unconnected
		if err := runtime.startDocument(ctx, area, state); err != nil {
			t.Fatal(err)
		}
		return runtime
	}
	call := func(runtime *container, operation string) wire.SettingsDocumentAnswer {
		t.Helper()
		out, err := settingsMethods(t, runtime.computer().settings, runtime.computer().settingsClaim)["computer.settings.document.publish"].Handle(ctx, envelope.Request{OperationID: operation, Body: json.RawMessage(`{}`)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		var answer wire.SettingsDocumentAnswer
		if err := json.Unmarshal(out.Data, &answer); err != nil {
			t.Fatal(err)
		}
		return answer
	}
	if answer := call(start(), "publish-established"); answer.Status != "done" {
		t.Fatal(answer.Status, answer.Code)
	}
	before, err := store.Status(ctx)
	if err != nil || before.Generation == 0 {
		t.Fatal("no approval was published", before, err)
	}
	saved := filepath.Join(state, "config.json")
	if err := os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"publish-lost", "publish-lost-again"} {
		answer := call(start(), operation)
		if answer.Status == "done" || answer.State.Document != nil || answer.State.Error == nil || *answer.State.Error != "SETTINGS_READ_FAILED" {
			t.Fatal("served over a lost document", answer.Status)
		}
		if _, err := os.Lstat(saved); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a default was written", err)
		}
		if after, err := store.Status(ctx); err != nil || after != before {
			t.Fatal("the store moved", before, after, err)
		}
	}
}

const deliveryOperation = "00000000-0000-4000-8000-000000000003"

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

// pendingOf is a stored pending edit as the folder commands name it.
func pendingOf(p deliverydomain.Pending) folder.Pending {
	return folder.Pending{Backend: p.Backend, OperationID: p.OperationID, ProfileID: p.ProfileID, WorkspaceID: p.WorkspaceID,
		RelativePath: p.RelativePath, BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt, ComputerGeneration: p.ComputerGeneration}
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

func (s *SettingsMutationIngress) freezeForRetirement() error { return s.owned().Retire() }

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

// endCommand admits attempt under operation and ends it as unknown.
func endCommand(t *testing.T, s *SettingsMutationIngress, operation string, attempt *commandcap.Attempt) {
	t.Helper()
	refusal, err := commandsLedger(s).Admit(context.Background(), repo.LedgerAdmission[*commandcap.Attempt]{OperationID: operation, Attempt: attempt,
		Decide: func(repo.LedgerHeld[*commandcap.Attempt]) ledgerdomain.Refusal { return ledgerdomain.Admitted }})
	if err != nil || refusal != ledgerdomain.Admitted {
		t.Fatal("attempt not admitted", refusal, err)
	}
	commandsLedger(s).With(func(held repo.LedgerHeld[*commandcap.Attempt]) { held.Finish(operation, ledgerdomain.Outcome{}) })
}

// admitEdit admits a Settings edit of operation, which is pending until its
// admission finishes.
func admitEdit(t *testing.T, s *SettingsMutationIngress, operation string) repo.SettingsAdmission {
	t.Helper()
	refusal, admission, err := s.AdmitEdit(context.Background(), operation, ledgerdomain.Edit{Workspace: "work", Path: "note.md"})
	if err != nil || refusal != ledgerdomain.Admitted {
		t.Fatal("edit not admitted", refusal, err)
	}
	return admission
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

func TestNativeSettingsMutationNormalRuntimeAndCleanRejoin(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(workspace, "note.md")
	const original = "one old fragment\n"
	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	before, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(original))
	request := wire.ComputerSettingsEditRequest{Publication: publication, WorkspaceId: "00000000-0000-4000-8000-000000000004", RelativePath: "note.md", ExpectedSHA256: hex.EncodeToString(hash[:]), Edits: []wire.ComputerTextEdit{{OldText: "old", NewText: "new"}}}
	store := &deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: deliverydomain.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}}
	withDeliveryStore(t, runtime, store)
	out, err := deliveryRoot{owner: runtime.computer().settingsDelivery}.apply(context.Background(), deliveryOperation, request)
	if err != nil || !offered(out) {
		t.Fatalf("edit: %+v %v", out, err)
	}
	completed := out
	if completed.Phase != "completed" || completed.Retention != "durable" || completed.Written == nil {
		t.Fatalf("edit result: %+v", completed)
	}
	after, err := os.ReadFile(target)
	if err != nil || string(after) != "one new fragment\n" {
		t.Fatal("native edit did not publish exact text", err)
	}
	mutatedHash := sha256.Sum256(after)
	if completed.Written.AfterSHA256 != hex.EncodeToString(mutatedHash[:]) || completed.Written.BeforeSHA256 == nil || *completed.Written.BeforeSHA256 != request.ExpectedSHA256 {
		t.Fatal("receipt not actual bytes")
	}
	afterChat, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil || string(before) != string(afterChat) {
		t.Fatal("Settings created synthetic Chat/Task authority")
	}
	// Exact mutation root survived actual retirement and a distinct backend owner.
	terminal := preparedTerminal(t, runtime)
	if err := recordNativeTerminal(context.Background(), launch.Profile, terminal, func(wire.CoreRetirementAcknowledged) error { return nil }); err != nil {
		t.Fatal(err)
	}
	launch.StoreMode = "open"
	launch.HostLifetimeID, launch.ChildLaunchID = "host-2", "child-2"
	launch.PreviousHostDrainConfirmed = true
	next, err := composed(launch, "generation-2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := next.Close(); err != nil {
			t.Error(err)
		}
	})
	// Restore the actual saved pending fixture into the distinct delivery owner.
	withDeliveryStore(t, next, store)
	restored := deliveryRoot{owner: next.computer().settingsDelivery}
	redelivered, err := restored.observe(context.Background(), out.Receipt.Pending)
	if err != nil || !offered(redelivered) || redelivered.Phase != "completed" || redelivered.Receipt.Pending.ComputerGeneration != 1 {
		t.Fatalf("retained result: %+v %v", redelivered, err)
	}
	crossed := out.Receipt.Pending
	crossed.RelativePath = "other.md"
	if _, err := restored.observe(context.Background(), crossed); err == nil {
		t.Fatal("crossed path rejoined")
	}
	if err := restored.acknowledge(context.Background(), redelivered.Receipt.ID, redelivered.Receipt.Pending); err != nil {
		t.Fatal("ACK failed", err)
	}
	request.Publication = nativeSettingsPublication(t, next, workspace, 2)
	store.value.Current.Generation = 2
	if _, err := restored.apply(context.Background(), deliveryOperation, request); err == nil {
		t.Fatal("original operation readmitted")
	}
	conflict := request
	conflict.ExpectedSHA256 = strings.Repeat("0", 64)
	failed, err := restored.apply(context.Background(), "00000000-0000-4000-8000-000000000005", conflict)
	if err != nil || failed.Phase != "failed" || failed.Retention != "durable" {
		t.Fatalf("hash conflict not retained: %+v %v", failed, err)
	}
	unchanged, err := os.ReadFile(target)
	if err != nil || string(unchanged) != string(after) {
		t.Fatal("replay mutated target", err)
	}
	records, err := os.ReadDir(filepath.Join(launch.Profile.Root, "computer", "mutations"))
	if err != nil || len(records) != 2 {
		t.Fatal("unexpected mutation publications", err, len(records))
	}
}

func TestNativeSettingsMutationUnknownBlocksRetirement(t *testing.T) {
	for _, stage := range []string{"pending", "unknown", "memory_only"} {
		t.Run(stage, func(t *testing.T) {
			_, runtime := retirementStorageFixture(t, true)
			admission := admitEdit(t, viewMutations(runtime.computer().mutations), "uncertain")
			if stage != "pending" {
				admission.Finish(context.Background(), ledgerdomain.Outcome{}, nil)
			}
			out := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-uncertain"})
			ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "handoff-uncertain", ReceiptDigest: strings.Repeat("a", 64)})
			if out.Status != "unknown" || ack.Status != "refused" {
				t.Fatal("uncertain mutation licensed successor", out, ack)
			}
			head, err := runtime.chat().handoffRepo.Load(context.Background())
			if err != nil || head.Record != nil {
				t.Fatal("retirement publication preceded mutation gate", err)
			}
		})
	}
}

// recordNativeTerminal runs the composed terminal record under its former boot
// name and signature; the native fixtures record their terminal facts with it.
func recordNativeTerminal(ctx context.Context, profile profile.Binding, in wire.CoreTerminalObservation, acknowledge func(wire.CoreRetirementAcknowledged) error) error {
	var reply func(recovery.Acknowledgement) error
	if acknowledge != nil {
		reply = func(a recovery.Acknowledgement) error {
			return acknowledge(wire.CoreRetirementAcknowledged{HandoffId: a.HandoffID, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest})
		}
	}
	_, err := ChatInspection(BuildID).Record(ctx, chatinspection.RecordTerminalCommand{Profile: recovery.RecoveryProfile(profile),
		Observation: recovery.TerminalObservation{HandoffID: in.HandoffId, ReceiptDigest: in.ReceiptDigest, AckDigest: in.AckDigest, BackendGeneration: in.BackendGeneration,
			HostLifetimeID: in.HostLifetimeId, ChildLaunchID: in.ChildLaunchId, ExitCode: in.ExitCode, Signal: in.Signal, Forced: in.Forced}}, reply)
	return err
}

func preparedTerminal(t *testing.T, runtime *container) wire.CoreTerminalObservation {
	t.Helper()
	prepared := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
	if prepared.Status != "ok" {
		t.Fatalf("prepare: %+v", prepared)
	}
	var publication wire.CoreRetirementPrepared
	if json.Unmarshal(prepared.Data, &publication) != nil {
		t.Fatal("prepare decode")
	}
	ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest})
	if ack.Status != "ok" {
		t.Fatalf("ACK: %+v", ack)
	}
	var known wire.CoreRetirementAcknowledged
	if json.Unmarshal(ack.Data, &known) != nil {
		t.Fatal("ACK decode")
	}
	if repeated := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-2"}); repeated.Status == "ok" {
		t.Fatal("prepare replay")
	}
	if repeated := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest}); repeated.Status == "ok" {
		t.Fatal("ACK replay")
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}
	return wire.CoreTerminalObservation{HandoffId: known.HandoffId, ReceiptDigest: known.ReceiptDigest, AckDigest: known.AckDigest, BackendGeneration: "generation-1", HostLifetimeId: "host-1", ChildLaunchId: "child-1", ExitCode: "0", Signal: "", Forced: false}
}
