package boot

import (
	"context"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// SettingsMutationIngress composes a qualified exclusive journal/native owner.
// Its bounded operation ledger also owns prepared external connector attempts;
// closing a connector must not discard their uncertainty or retirement fences.
// It never provisions/migrates storage or translates legacy Settings Task IDs.
// NativeRuntime owns this journal only in a qualified version 2 profile.
// The host route and legacy writer cutover have separate acceptance gates.
type SettingsMutationIngress struct {
	computer     *ComputerIngress
	dependencies computerMutationDependencies
	// The one ledger owns the records, their admission state and the one
	// ledger lock; the self-test service owns the self-test state that lock
	// guards and reaches it only through its own view.
	*operationsvc.Records[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]
	selftest *selftestsvc.Service
}

func NewSettingsMutationIngress(computer *ComputerIngress, journal *mutationrepo.Repository, native *filesystem.Mutable) (*SettingsMutationIngress, error) {
	if journal == nil || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return settingsMutationIngress(computer, computerMutationDependencies{repository: journal, native: native, digester: filesystem.Digester{}})
}
func settingsMutationIngress(computer *ComputerIngress, d computerMutationDependencies) (*SettingsMutationIngress, error) {
	if computer == nil || !desktop.ValidID(computer.peer.ProfileId) || !desktop.ValidID(computer.ownerID) || !desktop.ValidID(computer.computerID) || d.repository == nil || d.native == nil || d.digester == nil {
		return nil, workspacect.StoreUnavailable()
	}
	s := &SettingsMutationIngress{computer: computer, dependencies: d}
	if err := settingsLedger(s, computer); err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return s, nil
}

// settingsLedger builds the owner's one ledger and its self-test service:
// the self-test state first, which the ledger's rules read under its lock,
// then the ledger over its own lock and its root's claim set, then the
// service over its own view of that ledger.
func settingsLedger(s *SettingsMutationIngress, root *ComputerIngress) error {
	gate := func() selftestsvc.Gate { return &sync.Mutex{} }
	state, err := selftestsvc.NewState(gate)
	if err != nil {
		return err
	}
	s.Records, err = operationsvc.NewRecords[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt](operationsvc.LedgerDependencies{Gate: new(sync.Mutex), Claims: root.operations,
		Staging: operationsvc.Staging{Ready: s.ledgerReady, Pending: state.Pending, Parent: state.Parent, Retire: state.Retire}}, root.claim)
	if err != nil {
		return err
	}
	view, err := s.Stages()
	if err != nil {
		return err
	}
	s.selftest, err = selftestsvc.New(selftestsvc.Dependencies{State: state, Ledger: view, Gate: gate, Collectors: func(original string) []string { return selftestsvc.Collectors(original, desktop.ValidID) }, Valid: desktop.ValidID, AfterFunc: context.AfterFunc, Timers: systemclock.System{}})
	return err
}

// The ledger reads this with its lock held.
func (s *SettingsMutationIngress) ledgerReady() bool {
	return s.dependencies.repository != nil && s.dependencies.native != nil && s.dependencies.digester != nil
}

func (s *SettingsMutationIngress) selection(operation string, generation uint64) mutationsvc.OwnerSelection {
	return mutationsvc.OwnerSelection{OperationID: operation, OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID, ComputerGeneration: generation}
}

// mutation is the Settings edit adapter over this owner as it is now. A nil
// owner has the zero adapter, which refuses.
func (s *SettingsMutationIngress) mutation() (m settingsdesktop.Mutation) {
	if s == nil {
		return m
	}
	return settingsdesktop.Mutation{Ledger: s.Records,
		OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID,
		Renew: s.computer.refreshCurrentApproval,
		Authority: func(ctx context.Context, publication wire.ComputerAuthorityPublication) (computerport.CurrentOwnerApproval, error) {
			return s.computer.settingsAuthority(ctx, publication)
		},
		Repository: s.dependencies.repository, Native: s.dependencies.native, Digester: s.dependencies.digester,
		Clock: s.computer.clock, Fallback: accessrepo.Clock{}}
}
func (s *SettingsMutationIngress) edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
	return s.mutation().Edit(ctx, operation, in)
}
func (s *SettingsMutationIngress) observe(ctx context.Context, in wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
	return s.mutation().Observe(ctx, in)
}

// selfTestOwner is the self-test's scratch effects over this owner as it is
// now. A nil owner has the zero value, and one without its root has no
// authority: both refuse.
func (s *SettingsMutationIngress) selfTestOwner() (o selftestdesktop.Owner) {
	if s == nil {
		return o
	}
	o = selftestdesktop.Owner{Service: s.selftest, Repository: s.dependencies.repository, Native: s.dependencies.native, Digester: s.dependencies.digester, Fallback: accessrepo.Clock{}}
	if s.computer == nil {
		return o
	}
	o.Identity = selftestsvc.Owner{OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID}
	o.Renew, o.Clock = s.computer.refreshCurrentApproval, s.computer.clock
	o.Authority = func(ctx context.Context, publication connectordomain.Publication) (computerport.CurrentOwnerApproval, error) {
		return s.computer.settingsAuthority(ctx, connectordesktop.PublicationToWire(publication))
	}
	return o
}

// freezeForRetirement blocks new admissions before judging this actual owner.
// Pending/unknown publication and memory-only results cannot be replaced by a
// fresh journal owner, even if visible disk bytes later look complete. A known
// durable result remains observable after clean restart; delivery ACK is separate.
func (s *SettingsMutationIngress) freezeForRetirement() error {
	if s == nil {
		return nil
	}
	parent, _ := s.selftest.FreezeParent(context.Background(), selftestsvc.FreezeParentCommand{})
	unconfirmed := parent.Busy
	out, err := s.Freeze(context.Background(), operationsvc.FreezeCommand{Unconfirmed: unconfirmed,
		Unknown: &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}})
	if err != nil {
		return err
	}
	return out.Retired
}
