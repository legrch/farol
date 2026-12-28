package preservation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// planner records each selection the empty policy port receives.
type planner struct {
	calls []recovery.EmptyRecoverySelection
	err   error
}

func (p *planner) Select(s recovery.EmptyRecoverySelection, _ recovery.EmptyRecoveryObservation, _ capability.EmptyRecoveryRecordValidator) (*recovery.EmptyRecoveryPlan, error) {
	p.calls = append(p.calls, s)
	if p.err != nil {
		return nil, p.err
	}
	return &recovery.EmptyRecoveryPlan{Selection: s, ArchiveName: "chat-retired-" + s.OperationID}, nil
}

// consumed is a consumed empty selection, its observation and its head, which
// pass every comparison Select adds to the empty policy.
func consumed() (recovery.PreservedRecoverySelection, store.PreservedRecoveryObservation, *handoff.Head) {
	s := input().Selection
	o := store.PreservedRecoveryObservation{Scope: scope, ParentRoot: parentID, ChatRoot: chatID, ResultsRoot: chatID, HandoffDigest: digests[0], LifecycleDigest: digests[1], ResultsDigest: digests[2], HandoffSteps: 2, Incarnations: []string{"current"}}
	next := handoff.Binding{ProfileID: "p1", BackendGeneration: "current", ParentRoot: parentID, ChatRoot: chatID}
	head := &handoff.Head{Digest: digests[0], Record: &handoff.Record{Consumption: &handoff.Consumption{NextBinding: next}}}
	return s, o, head
}

func TestSelectRoutesConsumedEmptyHistoryThroughTheEmptyPolicy(t *testing.T) {
	s, o, head := consumed()
	p := &planner{}
	plan, err := Select(s, o, head, nil, nil, p)
	if err != nil || plan == nil || plan.Selection != s || plan.ArchiveName != "chat-retired-"+s.OperationID || plan.RetainsUnresolvedResults {
		t.Fatalf("Select = %+v, %v", plan, err)
	}
	want := recovery.EmptyRecoverySelection{OperationID: s.OperationID, Current: head.Record.Consumption.NextBinding, HeadDigest: s.HandoffDigest, LifecycleDigest: s.LifecycleDigest, Next: s.Next, BuildID: s.BuildID, HostLifetimeID: s.HostLifetimeID, ChildLaunchID: s.ChildLaunchID}
	if len(p.calls) != 1 || p.calls[0] != want {
		t.Fatalf("empty policy calls = %+v", p.calls)
	}
	failure := errors.New("empty policy")
	if plan, err := Select(s, o, head, nil, nil, &planner{err: failure}); err != failure || plan != nil {
		t.Fatalf("empty policy error = %+v, %v", plan, err)
	}
}

func TestSelectRefusesConsumedEmptyHistoryBeforeTheEmptyPolicy(t *testing.T) {
	for name, edit := range map[string]func(*recovery.PreservedRecoverySelection, *store.PreservedRecoveryObservation, **handoff.Head){
		"no head": func(_ *recovery.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **handoff.Head) {
			*h = nil
		},
		"no record": func(_ *recovery.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **handoff.Head) {
			(*h).Record = nil
		},
		"no consumption": func(_ *recovery.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **handoff.Head) {
			(*h).Record.Consumption = nil
		},
		"no stages": func(_ *recovery.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **handoff.Head) {
			o.HandoffSteps = 0
		},
		"1025 stages": func(_ *recovery.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **handoff.Head) {
			o.HandoffSteps = 1025
		},
		"handoff digest": func(s *recovery.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, _ **handoff.Head) {
			s.HandoffDigest[1] = 1
		},
		"lifecycle digest": func(s *recovery.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, _ **handoff.Head) {
			s.LifecycleDigest[1] = 1
		},
		"zero results": func(s *recovery.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **handoff.Head) {
			s.ResultsDigest, o.ResultsDigest = [32]byte{}, [32]byte{}
		},
		"results digest": func(s *recovery.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, _ **handoff.Head) {
			s.ResultsDigest[1] = 1
		},
		"scope": func(_ *recovery.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **handoff.Head) {
			o.Scope.BackendGeneration = "other"
		},
		"parent": func(_ *recovery.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **handoff.Head) {
			o.ParentRoot.Inode = 9
		},
		"chat": func(_ *recovery.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **handoff.Head) {
			o.ChatRoot.Inode = 9
		},
		"next binding parent": func(_ *recovery.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **handoff.Head) {
			(*h).Record.Consumption.NextBinding.ParentRoot.Inode = 9
		},
		"next binding chat": func(_ *recovery.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **handoff.Head) {
			(*h).Record.Consumption.NextBinding.ChatRoot.Inode = 9
		},
	} {
		s, o, head := consumed()
		edit(&s, &o, &head)
		p := &planner{}
		if plan, err := Select(s, o, head, nil, nil, p); err != recovery.Refused || plan != nil || len(p.calls) != 0 {
			t.Errorf("%s: Select = %+v, %v after %d empty policy calls", name, plan, err, len(p.calls))
		}
	}
	s, o, head := consumed()
	if plan, err := Select(s, o, head, nil, nil, nil); err != recovery.Refused || plan != nil {
		t.Errorf("no empty policy: Select = %+v, %v", plan, err)
	}
}

func TestSelectRoutesNonemptyAndRetiredHistoryAwayFromTheEmptyPolicy(t *testing.T) {
	for name, edit := range map[string]func(*store.PreservedRecoveryObservation){
		"writes":     func(o *store.PreservedRecoveryObservation) { o.WriteCount = 1 },
		"turns":      func(o *store.PreservedRecoveryObservation) { o.TurnCount = 1 },
		"plans":      func(o *store.PreservedRecoveryObservation) { o.PlanCount = 1 },
		"results":    func(o *store.PreservedRecoveryObservation) { o.ResultCount = 1 },
		"unresolved": func(o *store.PreservedRecoveryObservation) { o.ResultsUnresolved = true },
		"retired":    func(o *store.PreservedRecoveryObservation) { o.RetirementPresent = true },
	} {
		s, o, head := consumed()
		edit(&o)
		p := &planner{}
		// The fixture is no valid nonempty or retired selection, so each
		// policy refuses it; the empty policy is never asked.
		wantPlan, wantErr := SelectNonempty(s, o)
		if name == "retired" {
			wantPlan, wantErr = SelectRetiredEmpty(s, o, head, nil, nil)
		}
		plan, err := Select(s, o, head, nil, nil, p)
		if err != wantErr || plan != wantPlan || len(p.calls) != 0 || err == nil {
			t.Errorf("%s: Select = %+v, %v, want %+v, %v after %d empty policy calls", name, plan, err, wantPlan, wantErr, len(p.calls))
		}
	}
}

// witness records the records it was asked to validate.
type witness struct{ asked []handoff.Record }

func (w *witness) Validate(r handoff.Record) error {
	w.asked = append(w.asked, r)
	return nil
}

// selectable is consumed with the metadata that both archive selectors require.
func selectable() (recovery.PreservedRecoverySelection, store.PreservedRecoveryObservation, *handoff.Head) {
	s, o, head := consumed()
	o.ResultsStorageRoot = parentID
	o.HandoffSteps = 3
	return s, o, head
}

func TestSelectGivesEachArchiveRouteItsOwnEvidence(t *testing.T) {
	t.Run("nonempty", func(t *testing.T) {
		s, o, head := selectable()
		o.WriteCount = 1
		p, rules := &planner{}, &witness{}
		plan, err := Select(s, o, head, nil, rules, p)
		if err != nil || plan == nil || plan.ArchiveName != "chat-retired-"+s.OperationID || len(p.calls) != 0 || len(rules.asked) != 0 {
			t.Fatalf("Select = %+v, %v", plan, err)
		}
	})
	t.Run("retired", func(t *testing.T) {
		s, o, head := selectable()
		o.RetirementPresent = true
		publication := handoff.Publication{Binding: handoff.Binding{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration, ParentRoot: parentID, ChatRoot: chatID, HostLifetimeID: "retired-host", ChildLaunchID: "retired-child"}}
		exit := 0
		head.Record = &handoff.Record{Stage: handoff.Terminated, Publication: publication,
			Receipt:  domainjournal.RetirementReceipt{Write: domainjournal.RetirementWrite{Scope: scope, Root: chatID, PreviousRevision: 1, Revision: 2}},
			ACK:      &handoff.ACK{Publication: publication},
			Terminal: &handoff.Terminal{Publication: publication, KnownACKDigest: [32]byte{4}, Kind: handoff.NormalExit, StopMode: handoff.GracefulStop, ExitCode: &exit}}
		head.EmptyRetirementChain = true
		retired := &capability.RecordedEmptyRetirement{PreviousRevision: 1, Revision: 2}
		p, rules := &planner{}, &witness{}
		plan, err := Select(s, o, head, retired, rules, p)
		if err != nil || plan == nil || plan.ArchiveName != "chat-retired-"+s.OperationID || len(p.calls) != 0 {
			t.Fatalf("Select = %+v, %v", plan, err)
		}
		// The head, the recorded retirement and the rules are the ones given.
		if len(rules.asked) != 1 || rules.asked[0].Publication != publication {
			t.Fatalf("rules asked of %+v", rules.asked)
		}
		retired.Revision++
		if plan, err := Select(s, o, head, retired, rules, p); err != recovery.Refused || plan != nil {
			t.Fatalf("crossed retirement = %+v, %v", plan, err)
		}
	})
}
