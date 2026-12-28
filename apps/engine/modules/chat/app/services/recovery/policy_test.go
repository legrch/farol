package recovery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

type canonicalValidator struct{}

func (canonicalValidator) Validate(r domainhandoff.Record) error { return handoff.ValidateRecord(r) }

// These are canonical metadata fixtures, never a stopped-child or live origin
// proof. Native preservation and actual fresh retirement need separate tests.
func fixture() (domainrecovery.EmptyRecoverySelection, domainrecovery.EmptyRecoveryObservation) {
	parent := domainjournal.Root{Device: 1, Inode: 2, OwnerUID: 501}
	chat := domainjournal.Root{Device: 1, Inode: 3, OwnerUID: 501}
	original := domainhandoff.Binding{ProfileID: "profile", BackendGeneration: "original", BuildID: "old-build", HostLifetimeID: "original-host", ChildLaunchID: "original-child", ParentRoot: parent, ChatRoot: chat}
	current := original
	current.BackendGeneration, current.HostLifetimeID, current.ChildLaunchID = "failed-current", "failed-host", "failed-child"
	scope := domainjournal.Scope{ProfileID: "profile", BackendGeneration: current.BackendGeneration}
	p := domainhandoff.Publication{Binding: original, HandoffID: "original-handoff", ReceiptDigest: [32]byte{1}}
	zero := 0
	r := domainhandoff.Record{Version: 1, Stage: domainhandoff.Consumed, Origin: domainhandoff.LiveOwner, Publication: p,
		Receipt: domainjournal.RetirementReceipt{Write: domainjournal.RetirementWrite{Scope: domainjournal.Scope{ProfileID: "profile", BackendGeneration: "original"}, Root: chat, Revision: 1, Turns: []domainjournal.RetirementTurn{}}, PublicationDigest: p.ReceiptDigest},
		ACK:     &domainhandoff.ACK{Publication: p}, Terminal: &domainhandoff.Terminal{Publication: p, KnownACKDigest: [32]byte{2}, Kind: domainhandoff.NormalExit, StopMode: domainhandoff.GracefulStop, ExitCode: &zero},
		Consumption: &domainhandoff.Consumption{PreviousHostDrainConfirmed: true, Next: scope, NextBinding: current, AttemptID: "previous-consumption"}}
	if err := handoff.ValidateRecord(r); err != nil {
		panic(err)
	}
	s := domainrecovery.EmptyRecoverySelection{OperationID: "835a913b-bc20-42c6-bf56-9b83852cde3c", Current: current, HeadDigest: [32]byte{3}, LifecycleDigest: [32]byte{4}, Next: domainjournal.Scope{ProfileID: "profile", BackendGeneration: "maintenance"}, BuildID: "current-build", HostLifetimeID: "maintenance-host", ChildLaunchID: "maintenance-child"}
	o := domainrecovery.EmptyRecoveryObservation{Head: domainhandoff.Head{Record: &r, Digest: s.HeadDigest, EmptyRetirementChain: true}, Scope: scope, Root: chat, LifecycleDigest: s.LifecycleDigest, Incarnations: []string{"original", "failed-current"}, ResultsRoot: chat, ResultsStorageRoot: domainjournal.Root{Device: 1, Inode: 4, OwnerUID: 501}}
	return s, o
}

func TestPlannerIsTheDomainRule(t *testing.T) {
	s, o := fixture()
	want, wantErr := domainrecovery.SelectEmpty(s, o, canonicalValidator{})
	got, err := (Planner{}).Select(s, o, canonicalValidator{})
	if err != wantErr || got == nil || want == nil || *got != *want {
		t.Fatalf("Planner.Select = %+v, %v, want %+v, %v", got, err, want, wantErr)
	}
	o.WriteCount = 1
	if p, err := (Planner{}).Select(s, o, canonicalValidator{}); p != nil || err != domainrecovery.EmptyRefused {
		t.Fatalf("nonempty observation = %+v, %v", p, err)
	}
}
