package recovery

import (
	"crypto/sha256"
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// Metadata fixtures only. These prove no profile/process closure, native claim,
// original runtime ACK, archive effect or fresh live-owner retirement.
func interruptedFixture() (domainrecovery.InterruptedRetirementSelection, domainrecovery.InterruptedRetirementObservation) {
	parent := domainjournal.Root{Device: 1, Inode: 2, OwnerUID: 501}
	chat := domainjournal.Root{Device: 1, Inode: 3, OwnerUID: 501}
	b := domainhandoff.Binding{ProfileID: "profile", BackendGeneration: "d46bfba7", BuildID: "original-build", HostLifetimeID: "original-host", ChildLaunchID: "original-child", ParentRoot: parent, ChatRoot: chat}
	scope := domainjournal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
	w := domainjournal.RetirementWrite{Scope: scope, Root: chat, Revision: 1, Turns: []domainjournal.RetirementTurn{}}
	d := sha256.Sum256([]byte("canonical empty retired lifecycle fixture"))
	p := domainhandoff.Publication{Binding: b, HandoffID: "original-handoff", ReceiptDigest: d}
	r := domainhandoff.Record{Version: 1, Stage: domainhandoff.Acknowledged, Origin: domainhandoff.LiveOwner, Publication: p, Receipt: domainjournal.RetirementReceipt{Write: w, PublicationDigest: d}, ACK: &domainhandoff.ACK{Publication: p}}
	if err := handoff.ValidateRecord(r); err != nil {
		panic(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	h := sha256.Sum256(raw)
	s := domainrecovery.InterruptedRetirementSelection{EmptyRecoverySelection: domainrecovery.EmptyRecoverySelection{OperationID: "835a913b-bc20-42c6-bf56-9b83852cde3c", Current: b, HeadDigest: h, LifecycleDigest: d, Next: domainjournal.Scope{ProfileID: b.ProfileID, BackendGeneration: "fresh"}, BuildID: "fresh-build", HostLifetimeID: "fresh-host", ChildLaunchID: "fresh-child"}, OriginalHandoffID: p.HandoffID, ExpectedACKDigest: h}
	o := domainrecovery.InterruptedRetirementObservation{EmptyRecoveryObservation: domainrecovery.EmptyRecoveryObservation{Head: domainhandoff.Head{Record: &r, Digest: h, EmptyRetirementChain: true}, Scope: scope, Root: chat, LifecycleDigest: d, Incarnations: []string{"7e8cad", b.BackendGeneration}, RetirementPresent: true, ResultsRoot: chat, ResultsStorageRoot: domainjournal.Root{Device: 1, Inode: 4, OwnerUID: 501}}, Retirement: &w}
	return s, o
}

func TestSelectInterruptedIsTheDomainRule(t *testing.T) {
	s, o := interruptedFixture()
	want, wantErr := domainrecovery.SelectInterrupted(s, o, canonicalValidator{})
	got, err := selectInterrupted(s, o, canonicalValidator{})
	if err != wantErr || got == nil || want == nil || *got != *want {
		t.Fatalf("selectInterrupted = %+v, %v, want %+v, %v", got, err, want, wantErr)
	}
	if p, err := selectInterrupted(s, o, nil); p != nil || err != domainrecovery.InterruptedRefused {
		t.Fatalf("missing validator = %+v, %v", p, err)
	}
}
