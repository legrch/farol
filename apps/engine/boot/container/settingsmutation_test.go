package container

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/mapping"
)

// settingsMutationOperation is the data of one ledger record, which only the
// test seam reaches.
type settingsMutationOperation = operationsvc.Fields[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]

// taskSelection is the Task selection a publication record carries.
type taskSelection = publicationpeer.Selection

// SettingsMutationIngress is these composition tests' view of one mutation
// owner beside its root. dependencies and selftest are the owner's own.
type SettingsMutationIngress struct {
	*writeOwner
	dependencies *computercapability.MutationOwners
	selftest     *selftestsvc.Service
}

// viewMutations is the view of owner, nil for none.
func viewMutations(owner *writeOwner) *SettingsMutationIngress {
	if owner == nil {
		return nil
	}
	return &SettingsMutationIngress{writeOwner: owner, dependencies: &owner.Writes, selftest: owner.SelfTest}
}

// owned is the owner under the view, nil for no view.
func (s *SettingsMutationIngress) owned() *writeOwner {
	if s == nil {
		return nil
	}
	return s.writeOwner
}

// edit makes one edit through the owner itself, in the values of a delivery.
func (s *SettingsMutationIngress) edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*delivery.Outcome, error) {
	edits := make([]delivery.TextEdit, len(in.Edits))
	for i, v := range in.Edits {
		edits[i] = delivery.TextEdit{OldText: v.OldText, NewText: v.NewText}
	}
	return s.owned().Edits().Execute(ctx, delivery.Selection{OperationID: operation}, delivery.EditInput{WorkspaceID: in.WorkspaceId, Authority: mapping.PublicationFromWire(in.Publication),
		Operation: delivery.Edit{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256, Edits: edits}})
}

func (s *SettingsMutationIngress) freezeForRetirement() error { return s.owned().Retire() }

func newSettingsDelivery(mutations *SettingsMutationIngress, store delivery.Store) (*delivery.Delivery, error) {
	return mutations.owned().Delivery(store)
}

// Ledger and claim-set reads and writes for the operation pins below. Each
// takes the lock that guards its state today; a move of that state changes
// these helpers, not the pins.
// fixture reads the operation ledger without its lock, as tests read its
// fields before the ledger moved.
func (s *SettingsMutationIngress) fixture() operationsvc.RecordsFixture[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt] {
	return operationsvc.RecordsFixtureOf(s.Records)
}

// claims reads the root's claim set without its lock.
func (s *ComputerIngress) claims() operationsvc.Fixture { return operationsvc.FixtureOf(s.operations) }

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
func (s *ComputerIngress) rootState() publication.Fixture { return publication.FixtureOf(s.root) }

// withRenewalCurrent runs inspect while scope is current, as a refresh does.
func (s *ComputerIngress) withRenewalCurrent(ctx context.Context, scope *publication.Renewal, inspect func() error) error {
	return s.rootState().WithRenewalCurrent(ctx, scope, inspect)
}

// revoked reads the root's revocation as its claim set does.
func (s *ComputerIngress) revoked() bool { return s.rootState().Revoked() }

// known is the root's live publication record, nil without one.
func (s *ComputerIngress) known() *publication.Known { return s.rootState().Known() }

// setKnown replaces the root's publication record.
func (s *ComputerIngress) setKnown(known *publication.Known) { s.rootState().SetKnown(known) }

// receipt is the live record's wire receipt.
func (s *ComputerIngress) receipt() wire.ComputerAuthorityPublication {
	return mapping.PublicationToWire(s.known().Publication)
}

// task is the live record's Task selection, which tests may mutate.
func (s *ComputerIngress) task() *taskSelection { return s.known().Task.(*taskSelection) }

// withKnown installs a publication record on a literal root, as Publish
// does.
func withKnown(root *ComputerIngress, receipt wire.ComputerAuthorityPublication, approval authority.Approval) *ComputerIngress {
	root.setKnown(&publication.Known{Publication: mapping.PublicationFromWire(receipt), Approval: approval, Task: &taskSelection{}})
	return root
}

// withLedger gives a literal ledger owner its ledger, as its constructor does,
// holding records. Without a root it claims through a root of its own.
func withLedger(s *SettingsMutationIngress, records map[string]*settingsMutationOperation) *SettingsMutationIngress {
	// A literal owner is composed as any other, then loses its root, identity
	// and write owners: its ledger keeps only the claim set.
	root := withClaims(&ComputerIngress{peer: wire.Context{ProfileId: "profile"}, ownerID: "owner", computerID: "computer"})
	complete, _, _ := chatMutationDependencies()
	owner, err := SettingsMutations(root.held, root.root, root.operations, complete)
	if err != nil {
		panic(err)
	}
	owner.Root = mutationsvc.Root{Fallback: accessrepo.Clock{}}
	*s = *viewMutations(owner)
	for id, record := range records {
		s.fixture().Put(id, record)
	}
	return s
}

func operationClaimed(root *ComputerIngress, operation string) bool {
	root.held.State.Lock()
	defer root.held.State.Unlock()
	return root.claims().State(operation) != fence.Absent
}

func operationClaims(root *ComputerIngress) int {
	root.held.State.Lock()
	defer root.held.State.Unlock()
	return root.claims().Len()
}

// withStaging configures s's stage owner as its runtime does: the staging
// baseline, the owner when there is one, and the stage lifetime.
func withStaging(s *SettingsMutationIngress, baseline bool, owner *stageinfra.Owner, lifetime context.Context) *SettingsMutationIngress {
	var o selftestsvc.StageOwner
	if owner != nil {
		o = owner
	}
	_, _ = s.selftest.Configure(context.Background(), selftestsvc.ConfigureCommand{Baseline: baseline, Owner: o, Lifetime: lifetime})
	return s
}

// withStagingLedger is a literal ledger owner holding records whose stage
// owner is configured.
func withStagingLedger(baseline bool, owner *stageinfra.Owner, lifetime context.Context, records map[string]*settingsMutationOperation) *SettingsMutationIngress {
	return withStaging(withLedger(&SettingsMutationIngress{}, records), baseline, owner, lifetime)
}

// staging reads and sets the self-test state without the ledger lock.
func (s *SettingsMutationIngress) staging() selftestsvc.StateFixture {
	return selftestsvc.FixtureOf(s.selftest)
}

func editRun(run *selfTestRunLease, edit func(*selftestsvc.RunFixture)) {
	selftestsvc.EditRun(run, edit)
}

// A publication whose Store status cannot confirm the write is unknown under
// its own code and poisons the root.
func TestPublicationWithoutConfirmedStoreStateIsUnknown(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.ingress.store = unconfirmedPublicationStore{p.store}
	out, err := p.publishOnce(t, "unconfirmed", nil)
	if out != nil || err == nil || err.Error() != "COMPUTER_PUBLICATION_UNKNOWN" || p.store.updates != 1 || !p.ingress.rootState().Unknown() {
		t.Fatal(out, err, p.store.updates)
	}
}

type unconfirmedPublicationStore struct{ *taskPublicationStore }

func (s unconfirmedPublicationStore) Status(ctx context.Context) (accessrepo.Status, error) {
	status, err := s.taskPublicationStore.Status(ctx)
	if s.updates > 0 {
		status.Revision++
	}
	return status, err
}

type ownerRoot struct{ name string }

type ownerClock struct{ at time.Time }

func (c ownerClock) Now() time.Time { return c.at }

func ownerWrites() computercapability.MutationOwners {
	return computercapability.MutationOwners{Repository: struct{ repo.MutationJournal }{}, Native: struct{ store.MutableWorkspace }{}, Scratch: struct{ store.ScratchWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
}

// ownerInputs is one complete root, its claim set and the write owners.
type ownerInputs struct {
	mutationsvc.Root
	Claim  func(string) error
	Claims *operationsvc.Service
}

func (d ownerInputs) compose() (*writeOwner, error) { return WriteOwner(d.Root, d.Claim, d.Claims) }

func ownerDependencies(t *testing.T) ownerInputs {
	t.Helper()
	claims, err := operationsvc.New(operationsvc.Dependencies{Gate: &sync.Mutex{}, Revoked: func() bool { return false },
		Valid: func(string) bool { return true }, Unavailable: workspacect.StoreUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	return ownerInputs{Root: mutationsvc.Root{ID: mutationsvc.RootOf(&ownerRoot{"root"}),
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
		},
		Renew: func(context.Context) error { return nil },
		Authority: func(context.Context, connectordomain.Publication) (computercapability.CurrentOwnerApproval, error) {
			return nil, errors.New("authority")
		},
		Clock: func() port.Clock { return nil }, Fallback: ownerClock{time.Unix(1, 0)}, Writes: ownerWrites()},
		Claim: func(id string) error {
			_, err := claims.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: id})
			return err
		},
		Claims: claims}
}

func composedOwner(t *testing.T) *writeOwner {
	t.Helper()
	owner, err := ownerDependencies(t).compose()
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestOwnerNeedsAnIdentifiedRootAndCompleteWriteOwners(t *testing.T) {
	for name, edit := range map[string]func(*ownerInputs){
		"root":      func(d *ownerInputs) { d.ID = mutationsvc.RootID{} },
		"typed nil": func(d *ownerInputs) { d.ID = mutationsvc.RootOf((*ownerRoot)(nil)) },
		"identity":  func(d *ownerInputs) { d.Identity = nil },
		"renew":     func(d *ownerInputs) { d.Renew = nil },
		"authority": func(d *ownerInputs) { d.Authority = nil },
		"clock":     func(d *ownerInputs) { d.Clock = nil },
		"fallback":  func(d *ownerInputs) { d.Fallback = nil },
		"profile": func(d *ownerInputs) {
			d.Identity = func() authority.PublicationIdentity {
				return authority.PublicationIdentity{OwnerID: "owner", ComputerID: "computer"}
			}
		},
		"repository": func(d *ownerInputs) { d.Writes.Repository = nil },
		"native":     func(d *ownerInputs) { d.Writes.Native = nil },
		"scratch":    func(d *ownerInputs) { d.Writes.Scratch = nil },
		"digester":   func(d *ownerInputs) { d.Writes.Digester = nil },
		"claim set":  func(d *ownerInputs) { d.Claims = nil },
		"claim":      func(d *ownerInputs) { d.Claim = nil },
	} {
		d := ownerDependencies(t)
		edit(&d)
		if owner, err := d.compose(); owner != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Error(name, owner, err)
		}
	}
	owner := composedOwner(t)
	if owner.Records == nil || owner.SelfTest == nil || !owner.Ready() {
		t.Fatal("a complete root composed no ledger")
	}
	owner.Writes.Digester = nil
	if owner.Ready() {
		t.Fatal("the ledger did not read the write owners it holds now")
	}
}

// A runtime without a mutation owner is a nil owner: every surface is the zero
// one, which refuses, and retirement has nothing to do.
func TestAbsentOwnerHasNoSurface(t *testing.T) {
	var absent *writeOwner
	if !reflect.DeepEqual(absent.Scratch(), selftestsvc.Scratch{}) {
		t.Fatal("an absent owner has scratch effects")
	}
	if writer := absent.Writer(mutationsvc.RootID{}); writer != (connectorrpc.Writer{}) || absent.Joined(mutationsvc.RootID{}) {
		t.Fatal("an absent owner writes", writer)
	}
	if err := absent.Retire(); err != nil {
		t.Fatal(err)
	}
	const invalid = "COMPUTER_INVALID_REQUEST (contract)"
	if _, err := absent.Edits().Execute(context.Background(), delivery.Selection{}, delivery.EditInput{}); err == nil || err.Error() != invalid {
		t.Fatal("edit", err)
	}
	if _, err := absent.Edits().Observe(context.Background(), delivery.Selection{}, delivery.Observation{}); err == nil || err.Error() != invalid {
		t.Fatal("observe", err)
	}
	if out, err := absent.Delivery(&exchangeStore{}); out != nil || !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal("delivery", out, err)
	}
}

// Only the composing root itself is joined: another root of the same identity
// never writes through this owner.
func TestOwnerJoinsOnlyItsOwnRoot(t *testing.T) {
	owner := composedOwner(t)
	writer := owner.Writer(owner.ID).Edits
	if writer.Records == nil || !writer.Joined || writer.Repository != owner.Writes.Repository || writer.Native != owner.Writes.Native || writer.Digester != owner.Writes.Digester {
		t.Fatal("own root", writer)
	}
	another := mutationsvc.RootOf(&ownerRoot{"root"})
	if owner.Writer(another).Edits.Joined || owner.Joined(another) || owner.Joined(mutationsvc.RootID{}) {
		t.Fatal("another root was joined")
	}
}

func TestOwnerReadsItsRootWhenCalled(t *testing.T) {
	d := ownerDependencies(t)
	name, clock := "owner", port.Clock(nil)
	d.Identity = func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: "profile", OwnerID: name, ComputerID: "computer"}
	}
	d.Clock = func() port.Clock { return clock }
	var requested connectordomain.Publication
	d.Authority = func(_ context.Context, publication connectordomain.Publication) (computercapability.CurrentOwnerApproval, error) {
		requested = publication
		return nil, nil
	}
	owner, err := d.compose()
	if err != nil {
		t.Fatal(err)
	}
	name, clock = "later", ownerClock{time.Unix(2, 0)}
	m, scratch := owner.Settings(), owner.Scratch()
	if m.OwnerID != "later" || m.ProfileID != "profile" || m.ComputerID != "computer" || m.Clock != clock || m.Fallback != d.Fallback {
		t.Fatal("adapter", m)
	}
	engines, ok := scratch.Engines.(mutationsvc.SelfTest)
	if !ok || engines.OwnerID != "later" || engines.ProfileID != "profile" || engines.ComputerID != "computer" || engines.Repository != d.Writes.Repository || engines.Gate == nil {
		t.Fatal("engines", engines)
	}
	if scratch.Service != owner.SelfTest || scratch.Identity.OwnerID != "later" || scratch.Identity.ProfileID != "profile" ||
		scratch.Identity.ComputerID != "computer" || engines.Clock != clock || engines.Fallback != d.Fallback || engines.Renew == nil ||
		scratch.Repository != d.Writes.Repository || scratch.Native != d.Writes.Scratch || engines.Digester != d.Writes.Digester {
		t.Fatal("scratch", scratch)
	}
	want := connectordomain.Publication{Fence: "1", StoreRevision: "2", SettingsRevision: "3", Generation: "4", ApprovalDigest: "5", PublishOperationID: "6"}
	if _, err := engines.Authority(context.Background(), want); err != nil || requested != want {
		t.Fatal("authority", requested, err)
	}
	requested = connectordomain.Publication{}
	if _, err := m.Authority(context.Background(), want); err != nil || requested != want {
		t.Fatal("authority of an edit", requested, err)
	}
}

// An owner that lost its root keeps its service and write owners but has no
// authority, so its scratch effects and its delivery refuse.
func TestOwnerWithoutItsRootHasNoAuthority(t *testing.T) {
	owner := composedOwner(t)
	owner.Root = mutationsvc.Root{Writes: owner.Writes}
	scratch := owner.Scratch()
	if scratch.Service == nil || scratch.Repository == nil || scratch.Engines != nil || scratch.Identity.OwnerID != "" {
		t.Fatal("rootless scratch", scratch)
	}
	if out, err := owner.Delivery(&exchangeStore{}); out != nil || !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal("rootless delivery", out, err)
	}
}

type exchangeStore struct{ delivery.Store }

// The edits read the write owners at each call: an owner that lost its digester
// after they were composed refuses before it renews, admits or claims anything.
func TestComposedEditsRefuseWithoutTheDigester(t *testing.T) {
	d := ownerDependencies(t)
	renewed, claimed := 0, 0
	d.Renew = func(context.Context) error { renewed++; return nil }
	d.Claim = func(string) error { claimed++; return nil }
	owner, err := d.compose()
	if err != nil {
		t.Fatal(err)
	}
	edits := owner.Edits()
	edit := computercapability.EditInput{Authority: connectordomain.Publication{Fence: "1", StoreRevision: "1", SettingsRevision: "1", Generation: "1",
		ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publish"}, WorkspaceID: "work",
		Operation: state.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []state.TextEdit{{OldText: "a", NewText: "b"}}}}
	owner.Writes.Digester = nil
	out, err := edits.Execute(context.Background(), computercapability.EditSelection{OperationID: "op"}, edit)
	if out != nil || err == nil || err.Error() != "COMPUTER_INVALID_REQUEST (contract)" || renewed != 0 || claimed != 0 {
		t.Fatal(out, err, renewed, claimed)
	}
}

func TestOwnerStepsOfRetirementAndClose(t *testing.T) {
	owner := composedOwner(t)
	for i, step := range []func() error{owner.StopSelfTest, owner.JoinSelfTest, owner.JoinCollectors} {
		if err := step(); err != nil {
			t.Fatal("close step", i, err)
		}
	}
	retired := composedOwner(t)
	if refusal, _, err := composedOwner(t).AdmitEdit(context.Background(), "edit", ledger.Edit{}); refusal != ledger.Admitted || err != nil {
		t.Fatal("an active owner admits no edit", refusal, err)
	}
	if err := retired.Retire(); err != nil {
		t.Fatal(err)
	}
	if refusal, _, err := retired.AdmitEdit(context.Background(), "edit", ledger.Edit{}); refusal != ledger.Frozen || err != nil {
		t.Fatal("retirement left the ledger open", refusal, err)
	}
	d := ownerDependencies(t)
	d.Identity = func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: "00000000-0000-4000-8000-000000000001", OwnerID: "owner", ComputerID: "00000000-0000-4000-8000-000000000002"}
	}
	complete, err := d.compose()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := complete.Delivery(&exchangeStore{}); out == nil || err != nil {
		t.Fatal("delivery", out, err)
	}
}
