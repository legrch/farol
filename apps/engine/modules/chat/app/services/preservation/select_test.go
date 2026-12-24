package preservation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// planner records each selection the empty policy port receives.
type planner struct {
	calls []store.EmptyRecoverySelection
	err   error
}

func (p *planner) Select(s store.EmptyRecoverySelection, _ capability.EmptyRecoveryObservation, _ capability.EmptyRecoveryRecordValidator) (*store.EmptyRecoveryPlan, error) {
	p.calls = append(p.calls, s)
	if p.err != nil {
		return nil, p.err
	}
	return &store.EmptyRecoveryPlan{Selection: s, ArchiveName: "chat-retired-" + s.OperationID}, nil
}

// consumed is a consumed empty selection, its observation and its head, which
// pass every comparison Select adds to the empty policy.
func consumed() (store.PreservedRecoverySelection, store.PreservedRecoveryObservation, *repo.HandoffHead) {
	s := input().Selection
	o := store.PreservedRecoveryObservation{Scope: scope, ParentRoot: parentID, ChatRoot: chatID, ResultsRoot: chatID, HandoffDigest: digests[0], LifecycleDigest: digests[1], ResultsDigest: digests[2], HandoffSteps: 2, Incarnations: []string{"current"}}
	next := handoff.Binding{ProfileID: "p1", BackendGeneration: "current", ParentRoot: parentID, ChatRoot: chatID}
	head := &repo.HandoffHead{Digest: digests[0], Record: &handoff.Record{Consumption: &handoff.Consumption{NextBinding: next}}}
	return s, o, head
}

func TestSelectRoutesConsumedEmptyHistoryThroughTheEmptyPolicy(t *testing.T) {
	s, o, head := consumed()
	p := &planner{}
	plan, err := Select(s, o, head, nil, nil, p, archive.Policy{})
	if err != nil || plan == nil || plan.Selection != s || plan.ArchiveName != "chat-retired-"+s.OperationID || plan.RetainsUnresolvedResults {
		t.Fatalf("Select = %+v, %v", plan, err)
	}
	want := store.EmptyRecoverySelection{OperationID: s.OperationID, Current: head.Record.Consumption.NextBinding, HeadDigest: s.HandoffDigest, LifecycleDigest: s.LifecycleDigest, Next: s.Next, BuildID: s.BuildID, HostLifetimeID: s.HostLifetimeID, ChildLaunchID: s.ChildLaunchID}
	if len(p.calls) != 1 || p.calls[0] != want {
		t.Fatalf("empty policy calls = %+v", p.calls)
	}
	failure := errors.New("empty policy")
	if plan, err := Select(s, o, head, nil, nil, &planner{err: failure}, archive.Policy{}); err != failure || plan != nil {
		t.Fatalf("empty policy error = %+v, %v", plan, err)
	}
}

func TestSelectRefusesConsumedEmptyHistoryBeforeTheEmptyPolicy(t *testing.T) {
	for name, edit := range map[string]func(*store.PreservedRecoverySelection, *store.PreservedRecoveryObservation, **repo.HandoffHead){
		"no head": func(_ *store.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **repo.HandoffHead) {
			*h = nil
		},
		"no record": func(_ *store.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **repo.HandoffHead) {
			(*h).Record = nil
		},
		"no consumption": func(_ *store.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **repo.HandoffHead) {
			(*h).Record.Consumption = nil
		},
		"no stages": func(_ *store.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			o.HandoffSteps = 0
		},
		"1025 stages": func(_ *store.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			o.HandoffSteps = 1025
		},
		"handoff digest": func(s *store.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			s.HandoffDigest[1] = 1
		},
		"lifecycle digest": func(s *store.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			s.LifecycleDigest[1] = 1
		},
		"zero results": func(s *store.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			s.ResultsDigest, o.ResultsDigest = [32]byte{}, [32]byte{}
		},
		"results digest": func(s *store.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			s.ResultsDigest[1] = 1
		},
		"scope": func(_ *store.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			o.Scope.BackendGeneration = "other"
		},
		"parent": func(_ *store.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			o.ParentRoot.Inode = 9
		},
		"chat": func(_ *store.PreservedRecoverySelection, o *store.PreservedRecoveryObservation, _ **repo.HandoffHead) {
			o.ChatRoot.Inode = 9
		},
		"next binding parent": func(_ *store.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **repo.HandoffHead) {
			(*h).Record.Consumption.NextBinding.ParentRoot.Inode = 9
		},
		"next binding chat": func(_ *store.PreservedRecoverySelection, _ *store.PreservedRecoveryObservation, h **repo.HandoffHead) {
			(*h).Record.Consumption.NextBinding.ChatRoot.Inode = 9
		},
	} {
		s, o, head := consumed()
		edit(&s, &o, &head)
		p := &planner{}
		if plan, err := Select(s, o, head, nil, nil, p, archive.Policy{}); err != recovery.Refused || plan != nil || len(p.calls) != 0 {
			t.Errorf("%s: Select = %+v, %v after %d empty policy calls", name, plan, err, len(p.calls))
		}
	}
	s, o, head := consumed()
	if plan, err := Select(s, o, head, nil, nil, nil, archive.Policy{}); err != recovery.Refused || plan != nil {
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
		wantPlan, wantErr := (archive.Policy{}).Select(s, o)
		if name == "retired" {
			wantPlan, wantErr = (archive.Policy{}).SelectRetiredEmpty(s, o, head, nil, nil)
		}
		plan, err := Select(s, o, head, nil, nil, p, archive.Policy{})
		if err != wantErr || plan != wantPlan || len(p.calls) != 0 || err == nil {
			t.Errorf("%s: Select = %+v, %v, want %+v, %v after %d empty policy calls", name, plan, err, wantPlan, wantErr, len(p.calls))
		}
	}
}

// archives records which selector a history reached and what it was given.
type archives struct {
	calls []string
	plan  *store.PreservedRecoveryPlan
	head  *repo.HandoffHead
	at    *capability.RecordedEmptyRetirement
	rules capability.EmptyRecoveryRecordValidator
}

func (a *archives) Select(store.PreservedRecoverySelection, store.PreservedRecoveryObservation) (*store.PreservedRecoveryPlan, error) {
	a.calls = append(a.calls, "nonempty")
	return a.plan, nil
}

func (a *archives) SelectRetiredEmpty(_ store.PreservedRecoverySelection, _ store.PreservedRecoveryObservation, head *repo.HandoffHead, retired *capability.RecordedEmptyRetirement, rules capability.EmptyRecoveryRecordValidator) (*store.PreservedRecoveryPlan, error) {
	a.calls = append(a.calls, "retired")
	a.head, a.at, a.rules = head, retired, rules
	return a.plan, nil
}

func TestSelectGivesEachArchiveRouteItsOwnEvidence(t *testing.T) {
	retired := &capability.RecordedEmptyRetirement{Revision: 2}
	rules := &harness{}
	for name, tc := range map[string]struct {
		edit func(*store.PreservedRecoveryObservation)
		want string
	}{
		"nonempty": {func(o *store.PreservedRecoveryObservation) { o.WriteCount = 1 }, "nonempty"},
		"retired":  {func(o *store.PreservedRecoveryObservation) { o.RetirementPresent = true }, "retired"},
	} {
		s, o, head := consumed()
		tc.edit(&o)
		a := &archives{plan: &store.PreservedRecoveryPlan{ArchiveName: "chosen"}}
		plan, err := Select(s, o, head, retired, rules, &planner{}, a)
		if err != nil || plan != a.plan || len(a.calls) != 1 || a.calls[0] != tc.want {
			t.Fatalf("%s: Select = %+v, %v after %v", name, plan, err, a.calls)
		}
		if tc.want == "retired" && (a.head != head || a.at != retired || a.rules != rules) {
			t.Fatal("retired evidence lost")
		}
	}
}
