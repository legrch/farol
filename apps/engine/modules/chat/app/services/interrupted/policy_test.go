package interrupted

import (
	"crypto/sha256"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/recovery"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

type canonicalValidator struct{}

func (canonicalValidator) Validate(r domainhandoff.Record) error { return handoff.ValidateRecord(r) }

// Metadata fixtures only. These prove no profile/process closure, native claim,
// original runtime ACK, archive effect or fresh live-owner retirement.
func fixture() (capability.InterruptedRetirementSelection, capability.InterruptedRetirementObservation) {
	parent := journal.Root{Device: 1, Inode: 2, OwnerUID: 501}
	chat := journal.Root{Device: 1, Inode: 3, OwnerUID: 501}
	b := domainhandoff.Binding{ProfileID: "profile", BackendGeneration: "d46bfba7", BuildID: "original-build", HostLifetimeID: "original-host", ChildLaunchID: "original-child", ParentRoot: parent, ChatRoot: chat}
	scope := journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
	w := journal.RetirementWrite{Scope: scope, Root: chat, Revision: 1, Turns: []journal.RetirementTurn{}}
	d := sha256.Sum256([]byte("canonical empty retired lifecycle fixture"))
	p := domainhandoff.Publication{Binding: b, HandoffID: "original-handoff", ReceiptDigest: d}
	r := domainhandoff.Record{Version: 1, Stage: domainhandoff.Acknowledged, Origin: domainhandoff.LiveOwner, Publication: p, Receipt: journal.RetirementReceipt{Write: w, PublicationDigest: d}, ACK: &domainhandoff.ACK{Publication: p}}
	if err := handoff.ValidateRecord(r); err != nil {
		panic(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	h := sha256.Sum256(raw)
	s := capability.InterruptedRetirementSelection{EmptyRecoverySelection: domainrecovery.EmptyRecoverySelection{OperationID: "835a913b-bc20-42c6-bf56-9b83852cde3c", Current: b, HeadDigest: h, LifecycleDigest: d, Next: journal.Scope{ProfileID: b.ProfileID, BackendGeneration: "fresh"}, BuildID: "fresh-build", HostLifetimeID: "fresh-host", ChildLaunchID: "fresh-child"}, OriginalHandoffID: p.HandoffID, ExpectedACKDigest: h}
	o := capability.InterruptedRetirementObservation{EmptyRecoveryObservation: capability.EmptyRecoveryObservation{Head: domainhandoff.Head{Record: &r, Digest: h, EmptyRetirementChain: true}, Scope: scope, Root: chat, LifecycleDigest: d, Incarnations: []string{"7e8cad", b.BackendGeneration}, RetirementPresent: true, ResultsRoot: chat, ResultsStorageRoot: journal.Root{Device: 1, Inode: 4, OwnerUID: 501}}, Retirement: &w}
	return s, o
}

func TestSelectPreservesExactInterruptedRetirementWithoutCleanProof(t *testing.T) {
	s, o := fixture()
	before := domainhandoff.CopyRecord(*o.Head.Record)
	p, err := Select(s, o, canonicalValidator{})
	if err != nil || p == nil || p.Selection != s.EmptyRecoverySelection || p.ArchiveName != "chat-retired-"+s.OperationID {
		t.Fatal(p, err)
	}
	if _, ok := any(p).(repo.CleanRetirement); ok {
		t.Fatal("preservation plan became CleanRetirement")
	}
	if !reflect.DeepEqual(before, *o.Head.Record) || o.Head.Record.Terminal != nil || o.Head.Record.Consumption != nil {
		t.Fatal("old unknown head changed")
	}
	if p, err := recovery.Select(s.EmptyRecoverySelection, o.EmptyRecoveryObservation, canonicalValidator{}); p != nil || err != recovery.Refused {
		t.Fatal("interrupted ACK broadened prior empty recovery", p, err)
	}
	// Same-build fresh owners are allowed; freshness concerns host, child and
	// backend identities rather than requiring a software update.
	s.BuildID = s.Current.BuildID
	if p, err := Select(s, o, canonicalValidator{}); p == nil || err != nil {
		t.Fatal("fresh owner unnecessarily requires another build", p, err)
	}
}

func TestSelectRefusesStaleCrossedNonemptyOrInventedClosure(t *testing.T) {
	checks := map[string]func(*capability.InterruptedRetirementSelection, *capability.InterruptedRetirementObservation){
		"operation traversal": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.OperationID = "../chat"
		},
		"operation uppercase": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.OperationID = "835A913b-bc20-42c6-bf56-9b83852cde3c"
		},
		"missing handoff ID": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.OriginalHandoffID = ""
		},
		"wrong handoff ID": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.OriginalHandoffID = "other"
		},
		"zero head": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.HeadDigest = [32]byte{}
		},
		"zero ACK": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.ExpectedACKDigest = [32]byte{}
		},
		"ACK mismatch": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.ExpectedACKDigest[0]++
		},
		"stale head": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Digest[0]++
		},
		"nil head": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record = nil
		},
		"nonempty prefix": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.EmptyRetirementChain = false
		},
		"captured stage": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Stage = domainhandoff.Captured
			o.Head.Record.ACK = nil
		},
		"terminal stage": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Stage = domainhandoff.Terminated
		},
		"consumed stage": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Stage = domainhandoff.Consumed
		},
		"invented terminal": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Terminal = &domainhandoff.Terminal{}
		},
		"invented consumption": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Consumption = &domainhandoff.Consumption{}
		},
		"not live origin": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Origin = ""
		},
		"missing ACK": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.ACK = nil
		},
		"ACK publication": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.ACK.Publication.HandoffID = "other"
		},
		"prior is not current": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.BackendGeneration = "7e8cad"
		},
		"binding build": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.BuildID = "other"
		},
		"binding host": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.HostLifetimeID = "other"
		},
		"binding child": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.ChildLaunchID = "other"
		},
		"binding parent": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.ParentRoot.Inode++
		},
		"binding chat": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.ChatRoot.Inode++
		},
		"roots aliased": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.ParentRoot = s.Current.ChatRoot
		},
		"roots device": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.ParentRoot.Device++
		},
		"roots owner": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.ParentRoot.OwnerUID++
		},
		"zero root": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.ChatRoot.Inode = 0
		},
		"invalid ID": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Current.ProfileID = "bad profile"
		},
		"invalid UTF8": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.BuildID = string([]byte{0xff})
		},
		"scope generation": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Scope.BackendGeneration = "7e8cad"
		},
		"scope profile": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Scope.ProfileID = "other"
		},
		"journal root": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Root.Inode++
		},
		"selected lifecycle": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.LifecycleDigest[0]++
		},
		"zero lifecycle": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.LifecycleDigest = [32]byte{}
		},
		"observed lifecycle": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.LifecycleDigest[0]++
		},
		"receipt digest equality": func(s *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			s.LifecycleDigest[0]++
			o.LifecycleDigest = s.LifecycleDigest
		},
		"receipt publication": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Receipt.PublicationDigest[0]++
		},
		"receipt scope": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Receipt.Write.Scope.BackendGeneration = "7e8cad"
		},
		"receipt root": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Head.Record.Receipt.Write.Root.Inode++
		},
		"writes": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.WriteCount = 1
		},
		"negative writes": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.WriteCount = -1
		},
		"turns": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.TurnCount = 1
		},
		"retirement flag": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.RetirementPresent = false
		},
		"nil retirement": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Retirement = nil
		},
		"retirement scope": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Retirement.Scope.BackendGeneration = "7e8cad"
		},
		"retirement root": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Retirement.Root.Inode++
		},
		"previous revision": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Retirement.PreviousRevision = 1
		},
		"revision": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Retirement.Revision = 2
		},
		"nil turns": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Retirement.Turns = nil
		},
		"nonempty retirement": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Retirement.Turns = []journal.RetirementTurn{{}}
		},
		"results": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.ResultCount = 1
		},
		"negative results": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.ResultCount = -1
		},
		"results parent": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.ResultsRoot.Inode++
		},
		"results alias": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.ResultsStorageRoot = o.Root
		},
		"results zero identity": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.ResultsStorageRoot.Inode = 0
		},
		"results device": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.ResultsStorageRoot.Device++
		},
		"results owner": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.ResultsStorageRoot.OwnerUID++
		},
		"reuse current": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Next.BackendGeneration = "d46bfba7"
		},
		"reuse prior": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Next.BackendGeneration = "7e8cad"
		},
		"next profile": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.Next.ProfileID = "other"
		},
		"missing next build": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.BuildID = ""
		},
		"reuse host": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.HostLifetimeID = s.Current.HostLifetimeID
		},
		"reuse child": func(s *capability.InterruptedRetirementSelection, _ *capability.InterruptedRetirementObservation) {
			s.ChildLaunchID = s.Current.ChildLaunchID
		},
		"missing incarnations": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Incarnations = nil
		},
		"repeated incarnation": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Incarnations = []string{"d46bfba7", "d46bfba7"}
		},
		"invalid incarnation": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Incarnations[0] = "bad generation"
		},
		"wrong final incarnation": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Incarnations = []string{"d46bfba7", "7e8cad"}
		},
		"over budget": func(_ *capability.InterruptedRetirementSelection, o *capability.InterruptedRetirementObservation) {
			o.Incarnations = make([]string, 4097)
		},
	}
	for name, change := range checks {
		t.Run(name, func(t *testing.T) {
			s, o := fixture()
			change(&s, &o)
			before, _ := json.Marshal(o)
			if p, err := Select(s, o, canonicalValidator{}); p != nil || err != Refused {
				t.Fatal("unsafe selection", p, err)
			}
			after, _ := json.Marshal(o)
			if string(before) != string(after) {
				t.Fatal("refusal mutated observation")
			}
		})
	}
}

func TestSelectRefusesOriginalHandoffAsMaintenanceOperation(t *testing.T) {
	s, o := fixture()
	s.OriginalHandoffID = s.OperationID
	o.Head.Record.Publication.HandoffID = s.OriginalHandoffID
	o.Head.Record.ACK.Publication = o.Head.Record.Publication
	raw, err := json.Marshal(o.Head.Record)
	if err != nil {
		t.Fatal(err)
	}
	s.HeadDigest = sha256.Sum256(raw)
	s.ExpectedACKDigest, o.Head.Digest = s.HeadDigest, s.HeadDigest
	if p, err := Select(s, o, canonicalValidator{}); p != nil || err != Refused {
		t.Fatal("original unresolved handoff ID reused", p, err)
	}
}

type validatorFunc func(domainhandoff.Record) error

func (f validatorFunc) Validate(r domainhandoff.Record) error { return f(r) }

func TestSelectRequiresCanonicalOwnerAndCopiesValidatorInput(t *testing.T) {
	s, o := fixture()
	for _, validator := range []capability.EmptyRecoveryRecordValidator{nil, validatorFunc(func(domainhandoff.Record) error { return handoff.Invalid })} {
		if p, err := Select(s, o, validator); p != nil || err != Refused {
			t.Fatal("missing/rejecting canonical validator accepted", p, err)
		}
	}
	before := domainhandoff.CopyRecord(*o.Head.Record)
	validator := validatorFunc(func(r domainhandoff.Record) error {
		if err := handoff.ValidateRecord(r); err != nil {
			return err
		}
		r.ACK.Publication.HandoffID = "changed"
		r.Receipt.Write.Turns = append(r.Receipt.Write.Turns, journal.RetirementTurn{})
		return nil
	})
	if p, err := Select(s, o, validator); p == nil || err != nil || !reflect.DeepEqual(before, *o.Head.Record) {
		t.Fatal("validator input aliases observation", p, err)
	}
}

func TestPlannerIsSelect(t *testing.T) {
	s, o := fixture()
	want, wantErr := Select(s, o, canonicalValidator{})
	got, err := (Planner{}).Select(s, o, canonicalValidator{})
	if err != wantErr || got == nil || want == nil || *got != *want {
		t.Fatalf("Planner.Select = %+v, %v, want %+v, %v", got, err, want, wantErr)
	}
	if p, err := (Planner{}).Select(s, o, nil); p != nil || err == nil {
		t.Fatalf("missing validator = %+v, %v", p, err)
	}
}
