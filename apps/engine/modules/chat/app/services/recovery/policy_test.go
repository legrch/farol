package recovery

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

type canonicalValidator struct{}

func (canonicalValidator) Validate(r domainhandoff.Record) error { return handoff.ValidateRecord(r) }

// These are canonical metadata fixtures, never a stopped-child or live origin
// proof. Native preservation and actual fresh retirement need separate tests.
func fixture() (domainrecovery.EmptyRecoverySelection, capability.EmptyRecoveryObservation) {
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
	o := capability.EmptyRecoveryObservation{Head: domainhandoff.Head{Record: &r, Digest: s.HeadDigest, EmptyRetirementChain: true}, Scope: scope, Root: chat, LifecycleDigest: s.LifecycleDigest, Incarnations: []string{"original", "failed-current"}, ResultsRoot: chat, ResultsStorageRoot: domainjournal.Root{Device: 1, Inode: 4, OwnerUID: 501}}
	return s, o
}

func TestEmptyRecoverySelectionPreservesExactFailedBindingWithoutRetirement(t *testing.T) {
	s, o := fixture()
	p, err := Select(s, o, canonicalValidator{})
	if err != nil || p == nil || p.Selection != s || p.ArchiveName != "chat-retired-"+s.OperationID {
		t.Fatal(p, err)
	}
	if _, ok := any(p).(repo.CleanRetirement); ok {
		t.Fatal("maintenance projection became clean retirement")
	}
	if o.Head.Record.Stage != domainhandoff.Consumed || o.RetirementPresent {
		t.Fatal("selection mutated the old journal")
	}
}

func TestEmptyRecoveryRefusesNonemptyStaleUnknownOrReusedIncarnation(t *testing.T) {
	checks := map[string]func(*domainrecovery.EmptyRecoverySelection, *capability.EmptyRecoveryObservation){
		"writes": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.WriteCount = 1
		},
		"turns": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.TurnCount = 1
		},
		"negative count": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.ResultCount = -1
		},
		"retirement": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.RetirementPresent = true
		},
		"results": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.ResultCount = 1
		},
		"prefix nonempty": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Head.EmptyRetirementChain = false
		},
		"missing head": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Head.Record = nil
		},
		"head digest": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Head.Digest = [32]byte{5}
		},
		"lifecycle digest": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.LifecycleDigest = [32]byte{5}
		},
		"origin": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Head.Record.Origin = ""
		},
		"ACK": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Head.Record.ACK = nil
		},
		"terminal unknown": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Head.Record.Terminal = nil
		},
		"not consumed": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Head.Record.Stage = domainhandoff.Terminated
			o.Head.Record.Consumption = nil
		},
		"consumption binding": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Head.Record.Consumption.NextBinding.BuildID = "other-build"
		},
		"current scope": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Scope.BackendGeneration = "other"
		},
		"Chat root": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) { o.Root.Inode++ },
		"result root": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.ResultsRoot.Inode++
		},
		"result store owner": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.ResultsStorageRoot.OwnerUID++
		},
		"result root alias": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.ResultsStorageRoot = o.Root
		},
		"prior generation reused": func(s *domainrecovery.EmptyRecoverySelection, _ *capability.EmptyRecoveryObservation) {
			s.Next.BackendGeneration = "original"
		},
		"current generation reused": func(s *domainrecovery.EmptyRecoverySelection, _ *capability.EmptyRecoveryObservation) {
			s.Next.BackendGeneration = s.Current.BackendGeneration
		},
		"host reused": func(s *domainrecovery.EmptyRecoverySelection, _ *capability.EmptyRecoveryObservation) {
			s.HostLifetimeID = s.Current.HostLifetimeID
		},
		"child reused": func(s *domainrecovery.EmptyRecoverySelection, _ *capability.EmptyRecoveryObservation) {
			s.ChildLaunchID = s.Current.ChildLaunchID
		},
		"profile changed": func(s *domainrecovery.EmptyRecoverySelection, _ *capability.EmptyRecoveryObservation) {
			s.Next.ProfileID = "other"
		},
		"archive traversal": func(s *domainrecovery.EmptyRecoverySelection, _ *capability.EmptyRecoveryObservation) {
			s.OperationID = "../chat"
		},
		"missing incarnations": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Incarnations = nil
		},
		"repeated incarnation": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Incarnations = []string{"failed-current", "failed-current"}
		},
		"current incarnation missing": func(_ *domainrecovery.EmptyRecoverySelection, o *capability.EmptyRecoveryObservation) {
			o.Incarnations = []string{"original"}
		},
		"missing digest": func(s *domainrecovery.EmptyRecoverySelection, _ *capability.EmptyRecoveryObservation) {
			s.HeadDigest = [32]byte{}
		},
	}
	for name, change := range checks {
		t.Run(name, func(t *testing.T) {
			s, o := fixture()
			change(&s, &o)
			before := domainhandoff.CopyRecord(*fixtureRecord(&o))
			p, err := Select(s, o, canonicalValidator{})
			if err != Refused || p != nil {
				t.Fatal("unsafe selection", p, err)
			}
			if o.Head.Record != nil && !reflect.DeepEqual(*o.Head.Record, before) {
				t.Fatal("refusal changed old head")
			}
		})
	}
}

func TestEmptyRecoveryMissingCanonicalOwnerRefuses(t *testing.T) {
	s, o := fixture()
	if p, err := Select(s, o, nil); err != Refused || p != nil {
		t.Fatal(p, err)
	}
}

func fixtureRecord(o *capability.EmptyRecoveryObservation) *domainhandoff.Record {
	if o.Head.Record == nil {
		return &domainhandoff.Record{}
	}
	return o.Head.Record
}

func TestPlannerIsSelect(t *testing.T) {
	s, o := fixture()
	want, wantErr := Select(s, o, canonicalValidator{})
	got, err := (Planner{}).Select(s, o, canonicalValidator{})
	if err != wantErr || got == nil || want == nil || *got != *want {
		t.Fatalf("Planner.Select = %+v, %v, want %+v, %v", got, err, want, wantErr)
	}
	o.WriteCount = 1
	if p, err := (Planner{}).Select(s, o, canonicalValidator{}); p != nil || err != Refused {
		t.Fatalf("nonempty observation = %+v, %v", p, err)
	}
}
