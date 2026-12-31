package container

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	ledgercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	ledgerdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/mapping"
	rootstate "github.com/legrch/farol/tests/support/publication"
)

// settingsMutationOperation is the data of one ledger record, which only the
// test seam reaches.
type settingsMutationOperation = ledgercap.Fields[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]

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
	edits := make([]state.TextEdit, len(in.Edits))
	for i, v := range in.Edits {
		edits[i] = state.TextEdit{OldText: v.OldText, NewText: v.NewText}
	}
	return s.owned().Edits().Execute(ctx, delivery.Selection{OperationID: operation}, delivery.EditInput{WorkspaceID: in.WorkspaceId, Authority: mapping.PublicationFromWire(in.Publication),
		Operation: delivery.Edit{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256, Edits: edits}})
}

func (s *SettingsMutationIngress) freezeForRetirement() error { return s.owned().Retire() }

func newSettingsDelivery(mutations *SettingsMutationIngress, store delivery.Store) (*delivery.Capability, error) {
	return mutations.owned().Delivery(store)
}

// Ledger and claim-set reads and writes for the operation pins below. Each
// takes the lock that guards its state today; a move of that state changes
// these helpers, not the pins.
// fixture reads the operation ledger without its lock, as tests read its
// fields before the ledger moved.
func (s *SettingsMutationIngress) fixture() ledgercap.Fixture[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt] {
	return ledgercap.FixtureOf(s.Capability)
}

// claims reads the root's claim set without its lock.
func (s *ComputerIngress) claims() claimcap.Fixture { return claimcap.FixtureOf(s.operations) }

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

// withRenewalCurrent runs inspect while scope is current, as a refresh does.
func (s *ComputerIngress) withRenewalCurrent(ctx context.Context, scope *publication.Renewal, inspect func() error) error {
	return s.rootState().WithRenewalCurrent(ctx, scope, inspect)
}

// revoked reads the root's revocation as its claim set does.
func (s *ComputerIngress) revoked() bool { return s.rootState().Unknown() }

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

// editLedgerState changes the ledger's admission state with its Gate held,
// through a view of the ledger's own.
func editLedgerState(s *SettingsMutationIngress, change func(*ledgerdomain.State)) {
	view, err := s.Processes()
	if err != nil {
		panic(err)
	}
	view.With(func(held repo.LedgerHeld[*processsvc.Attempt]) { change(held.State()) })
}

// withStaging configures s's stage owner as its runtime does: the staging
// baseline, the owner when there is one, and the stage lifetime.
func withStaging(s *SettingsMutationIngress, baseline bool, owner *stageinfra.Owner, lifetime context.Context) *SettingsMutationIngress {
	var o selftestsvc.StageOwner
	if owner != nil {
		o = owner
	}
	selftestsvc.Bind(s.selftest, baseline, o, lifetime)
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
