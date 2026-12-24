package computerroot_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computercapability "github.com/legrch/farol/modules/computer/app/ports/capability"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"
	publicationpeer "github.com/legrch/farol/modules/task/infra/peer/publication"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
)

// settingsMutationOperation is the data of one ledger record, which only the
// test seam reaches.
type settingsMutationOperation = operationsvc.Fields[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]

// taskSelection is the Task selection a publication record carries.
type taskSelection = publicationpeer.Selection

// SettingsMutationIngress is these composition tests' view of one mutation
// owner beside its root. dependencies and selftest are the owner's own.
type SettingsMutationIngress struct {
	*settingsdesktop.Owner
	computer     *ComputerIngress
	dependencies *computercapability.RelayMutations
	selftest     *selftestsvc.Service
}

// viewMutations is the view of owner, nil for none.
func viewMutations(owner *settingsdesktop.Owner) *SettingsMutationIngress {
	if owner == nil {
		return nil
	}
	computer, _ := owner.Root.(*ComputerIngress)
	return &SettingsMutationIngress{Owner: owner, computer: computer, dependencies: &owner.Writes, selftest: owner.SelfTest}
}

func settingsMutationIngress(computer *ComputerIngress, d computercapability.RelayMutations) (*SettingsMutationIngress, error) {
	owner, err := settingsMutations(computer, d)
	return viewMutations(owner), err
}

// owned is the owner under the view, nil for no view.
func (s *SettingsMutationIngress) owned() *settingsdesktop.Owner {
	if s == nil {
		return nil
	}
	return s.Owner
}

func (s *SettingsMutationIngress) edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
	return s.owned().Edit(ctx, operation, in)
}

func (s *SettingsMutationIngress) observe(ctx context.Context, in wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
	return s.owned().Observe(ctx, in)
}

func (s *SettingsMutationIngress) freezeForRetirement() error { return s.owned().Retire() }

func (s *SettingsMutationIngress) selfTestOwner() selftestdesktop.Owner {
	return selftestdesktop.Owner(s.owned().Scratch())
}

// Real root/app/contract and framed Server with injected journal and native
// adapter. No profile/disk/process/Electron/provider effects occur here.
func settingsEditFixture(t *testing.T) (*SettingsMutationIngress, *settingsStoreFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerSettingsEditRequest) {
	t.Helper()
	root, store, _, list := settingsFixture(t)
	store.approval.Capabilities = []authority.Capability{authority.Write}
	store.approval.Workspaces[0].Access = authority.WriteAccess
	root.known().Approval = store.approval.Clone()
	deps, journal, native := chatMutationDependencies()
	joined, err := settingsMutationIngress(root, deps)
	if err != nil {
		t.Fatal(err)
	}
	return joined, store, journal, native, wire.ComputerSettingsEditRequest{Publication: list.Publication, WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []wire.ComputerTextEdit{{OldText: "old", NewText: "new"}}}
}

func settingsRead(operation string, in wire.ComputerSettingsEditRequest) wire.ComputerSettingsMutationRead {
	return wire.ComputerSettingsMutationRead{OperationId: operation, WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath, ComputerGeneration: in.Publication.Generation}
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
	service, err := computerRoot(root)
	if err != nil {
		panic(err)
	}
	root.bind(service)
	root.typed = typedCalls()
	root.intents, err = computerIntents(root)
	if err != nil {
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

// poison marks the root unknown, as a Store effect of unknown outcome does.
func (s *ComputerIngress) poison() {
	_, _ = s.root.Poison(context.Background(), publication.PoisonCommand{})
}

// revoked reads the root's revocation as its claim set does.
func (s *ComputerIngress) revoked() bool { return s.rootState().Revoked() }

// known is the root's live publication record, nil without one.
func (s *ComputerIngress) known() *publication.Known { return s.rootState().Known() }

// setKnown replaces the root's publication record.
func (s *ComputerIngress) setKnown(known *publication.Known) { s.rootState().SetKnown(known) }

// receipt is the live record's wire receipt.
func (s *ComputerIngress) receipt() wire.ComputerAuthorityPublication {
	return connectordesktop.PublicationToWire(s.known().Publication)
}

// attachedRenewal is the root's attached renewal.
func (s *ComputerIngress) attachedRenewal() *publication.Renewal { return s.rootState().Renewal() }

// withKnown installs a publication record on a literal root, as Publish
// does.
func withKnown(root *ComputerIngress, receipt wire.ComputerAuthorityPublication, approval authority.Approval) *ComputerIngress {
	root.setKnown(&publication.Known{Publication: connectordesktop.PublicationFromWire(receipt), Approval: approval, Task: &taskSelection{}})
	return root
}

// withLedger gives a literal ledger owner its ledger, as its constructor does,
// holding records. Without a root it claims through a root of its own.
func withLedger(s *SettingsMutationIngress, records map[string]*settingsMutationOperation) *SettingsMutationIngress {
	// A literal owner is composed as any other, then loses its root, identity
	// and write owners: its ledger keeps only the claim set.
	root := withClaims(&ComputerIngress{peer: wire.Context{ProfileId: "profile"}, ownerID: "owner", computerID: "computer"})
	complete, _, _ := chatMutationDependencies()
	owner, err := settingsMutations(root, complete)
	if err != nil {
		panic(err)
	}
	owner.OwnerDependencies = settingsdesktop.OwnerDependencies{Claim: root.claim, Claims: root.operations, Fallback: accessrepo.Clock{}}
	*s = *viewMutations(owner)
	for id, record := range records {
		s.fixture().Put(id, record)
	}
	return s
}

func ledgerSize(s *SettingsMutationIngress) int {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	return len(s.fixture().Records())
}

func ledgerRecord(s *SettingsMutationIngress, operation string) (settingsMutationOperation, bool) {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	record := s.fixture().Records()[operation]
	if record == nil {
		return settingsMutationOperation{}, false
	}
	return *record, true
}

func ledgerRecoveryReserved(s *SettingsMutationIngress) bool {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	return s.fixture().State().Reserved
}

// fillSettledLedger inserts n settled records with no owner, the state a
// known pure refusal leaves. They block nothing but the ledger ceiling.
func fillSettledLedger(t *testing.T, s *SettingsMutationIngress, n int) {
	t.Helper()
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	for i := range n {
		s.fixture().Put(fmt.Sprint("settled-filler-", i), &settingsMutationOperation{Settled: true})
	}
}

func dropLedgerRecord(s *SettingsMutationIngress, operation string) {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	s.fixture().Delete(operation)
}

func operationClaimed(root *ComputerIngress, operation string) bool {
	root.mu.Lock()
	defer root.mu.Unlock()
	return root.claims().State(operation) != fence.Absent
}

func operationClaims(root *ComputerIngress) int {
	root.mu.Lock()
	defer root.mu.Unlock()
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

// runState reads a run's guarded state without the ledger lock; editRun
// changes it.
func runState(run *selfTestRunLease) selftestsvc.RunFixture { return selftestsvc.RunFixtureOf(run) }

func editRun(run *selfTestRunLease, edit func(*selftestsvc.RunFixture)) {
	selftestsvc.EditRun(run, edit)
}
