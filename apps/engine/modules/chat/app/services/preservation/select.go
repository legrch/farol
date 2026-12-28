package preservation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// Select routes consumed history through the unchanged empty policy, and
// already retired empty history through its independently checked metadata
// selector; nonempty history goes to the archive policy. It selects only
// archive metadata under the same retained native claims; process exclusion,
// durable intent and a new real ACK and terminal remain separate.
func Select(s recovery.PreservedRecoverySelection, o store.PreservedRecoveryObservation, head *domainhandoff.Head, retired *capability.RecordedEmptyRetirement, records capability.EmptyRecoveryRecordValidator, empty capability.EmptyRecoveryPlanner, policy capability.ArchivePolicy) (*recovery.PreservedRecoveryPlan, error) {
	switch (recovery.PreservedHistory{WriteCount: o.WriteCount, TurnCount: o.TurnCount, PlanCount: o.PlanCount, ResultCount: o.ResultCount, ResultsUnresolved: o.ResultsUnresolved, RetirementPresent: o.RetirementPresent}).Route() {
	case recovery.PreservedNonempty:
		return policy.Select(s, o)
	case recovery.PreservedRetiredEmpty:
		return policy.SelectRetiredEmpty(s, o, head, retired, records)
	}
	// The empty policy validates consumed history and lifetime uniqueness. Keep
	// the enclosing selection's additional complete-results/stage comparisons.
	if empty == nil || head == nil || head.Record == nil || head.Record.Consumption == nil || o.HandoffSteps < 1 || o.HandoffSteps > 1024 || s.HandoffDigest != o.HandoffDigest || s.LifecycleDigest != o.LifecycleDigest || s.ResultsDigest == ([32]byte{}) || s.ResultsDigest != o.ResultsDigest || s.Current.Scope != o.Scope || s.Current.ParentRoot != o.ParentRoot || s.Current.ChatRoot != o.ChatRoot {
		return nil, recovery.Refused
	}
	e := recovery.EmptyRecoverySelection{OperationID: s.OperationID, Current: head.Record.Consumption.NextBinding, HeadDigest: s.HandoffDigest, LifecycleDigest: s.LifecycleDigest, Next: s.Next, BuildID: s.BuildID, HostLifetimeID: s.HostLifetimeID, ChildLaunchID: s.ChildLaunchID}
	v := capability.EmptyRecoveryObservation{Head: *head, Scope: o.Scope, Root: o.ChatRoot, LifecycleDigest: o.LifecycleDigest, Incarnations: o.Incarnations, WriteCount: o.WriteCount, TurnCount: o.TurnCount, RetirementPresent: o.RetirementPresent, ResultsRoot: o.ResultsRoot, ResultsStorageRoot: o.ResultsStorageRoot, ResultCount: o.ResultCount}
	if e.Current.ParentRoot != s.Current.ParentRoot || e.Current.ChatRoot != s.Current.ChatRoot {
		return nil, recovery.Refused
	}
	plan, err := empty.Select(e, v, records)
	if err != nil {
		return nil, err
	}
	return &recovery.PreservedRecoveryPlan{Selection: s, ArchiveName: plan.ArchiveName}, nil
}
