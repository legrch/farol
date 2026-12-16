package boot

import (
	"context"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"

	"github.com/legrch/farol/modules/computer/app/port"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	ledgerdomain "github.com/legrch/farol/modules/computer/domain/ledger"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// selfTestRunLease is an internal exclusion token, not authority to touch a
// workspace. The selected operations still acquire their ordinary authority.
// This first slice can abandon only before any operation has been admitted.
type selfTestRunLease struct {
	ledger               *SettingsMutationIngress
	operation, workspace string
	ctx                  context.Context
	cancel               context.CancelFunc
	stop                 func() bool
	autoStop             func() bool
	released             chan struct{}
	active               bool                         // protected by the ledger gate (lockLedger)
	callDone             chan struct{}                // protected by the ledger gate (lockLedger)
	cleanupStarted       bool                         // protected by the ledger gate (lockLedger); never retried
	fixtureWriteStarted  bool                         // protected by the ledger gate (lockLedger); never retried
	fixtureEditStarted   bool                         // protected by the ledger gate (lockLedger); never retried
	fixtureWriteHash     string                       // set only from the durable original receipt
	fixtureFileIdentity  mutation.DirectoryIdentity   // in-memory native publication witness
	fixtureFileHash      string                       // bound to that exact witness
	fixtureOperation     string                       // exact durable connector operation
	fixtureCustody       port.ScratchFileCustody      // protected by the ledger gate (lockLedger)
	scratchCustody       port.ScratchDirectoryCustody // protected by the ledger gate (lockLedger)
	scratchIdentity      mutation.DirectoryIdentity
	token                port.RunToken // its records keep its address
}

// owner is the token the run's records keep, nil for no run.
func (r *selfTestRunLease) owner() *port.RunToken {
	if r == nil {
		return nil
	}
	return &r.token
}

func (s *SettingsMutationIngress) beginSelfTestRun(ctx context.Context, operation, workspace string) (*selfTestRunLease, error) {
	if s == nil || ctx == nil || ctx.Err() != nil || !mutation.ScratchLeaf(mutation.ScratchPath(operation)) || !mutation.Identifier(workspace, 120) {
		return nil, workspacect.StoreUnavailable()
	}
	held := s.lockLedger()
	defer held.Leave()
	if !s.stageBaseline || s.stageOwner == nil || s.stageLifetime == nil || s.stageLifetime.Err() != nil || held.Record(operation) != nil || s.selfTestRun != nil || s.scratchPreflight != nil || s.stagePending || s.stageClosed || held.State().Frozen || held.State().Draining || held.State().Reserved || held.State().Retired != nil || ctx.Err() != nil {
		return nil, workspacect.StoreUnavailable()
	}
	for _, previous := range held.Records() {
		if !stagingPriorEligible(previous) {
			return nil, workspacect.StoreUnavailable()
		}
	}
	bounded, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.stageLifetime, cancel)
	run := &selfTestRunLease{ledger: s, operation: operation, workspace: workspace, ctx: bounded, cancel: cancel, stop: stop, released: make(chan struct{})}
	s.selfTestRun = run
	run.autoStop = context.AfterFunc(bounded, func() { _ = run.abandonUnstarted() })
	return run, nil
}

// abandonUnstarted never removes a fixture or settles a journal entry. A run
// that reached admission retains its fence until an actual cleanup owner exists.
func (r *selfTestRunLease) abandonUnstarted() error {
	if r == nil || r.ledger == nil {
		return workspacect.StoreUnavailable()
	}
	s := r.ledger
	held := s.lockLedger()
	defer held.Leave()
	if !r.abandonUnstartedLocked(heldEntry(held)) {
		return workspacect.StoreUnavailable()
	}
	return nil
}

func (r *selfTestRunLease) abandonUnstartedLocked(entry func(string) ledgerdomain.Entry) bool {
	s := r.ledger
	if s.selfTestRun != r || r.active || s.stagePending || !entry(r.operation).Missing {
		return false
	}
	s.selfTestRun = nil
	close(r.released)
	r.stop()
	if r.autoStop != nil {
		r.autoStop()
	}
	r.cancel()
	return true
}

// heldEntry reads records through a held Scope, Missing for none.
func heldEntry(held *operationsvc.Scope[*settingsMutationOperation]) func(string) ledgerdomain.Entry {
	return func(id string) ledgerdomain.Entry {
		if r := held.Record(id); r != nil {
			return r.Entry()
		}
		return ledgerdomain.Entry{Missing: true}
	}
}
