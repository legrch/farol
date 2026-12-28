package recovery

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// RecordValidator judges one persisted handoff record by the handoff owner's
// canonical rules; recovery defines no second codec.
type RecordValidator interface {
	Validate(handoff.Record) error
}

// EmptyRecoveryObservation is supplied only by bounded canonical inspectors
// while their existing claims remain held. No prompt, result or handle crosses
// this boundary. Process closure and unrelated owner settlement belong to the
// enclosing trusted maintenance guard, not these journal projections.
type EmptyRecoveryObservation struct {
	Head                            handoff.Head
	Scope                           journal.Scope
	Root                            journal.Root
	LifecycleDigest                 [32]byte
	Incarnations                    []string
	WriteCount, TurnCount           int
	RetirementPresent               bool
	ResultsRoot, ResultsStorageRoot journal.Root
	ResultCount                     int
}

// SelectEmpty compares a previously selected exact failed incarnation with current
// canonical observations. Its success is only one prerequisite: native locks,
// process absence, enclosing profile lease, Computer settlement and durable
// preservation are still required before an effect. Historical terminal/ACK
// fields do not establish the closure of the consumed successor.
func SelectEmpty(s EmptyRecoverySelection, o EmptyRecoveryObservation, validator RecordValidator) (*EmptyRecoveryPlan, error) {
	b := s.Current
	if !OperationID(s.OperationID) || !opaque.Valid(b.ProfileID) || !opaque.Valid(b.BackendGeneration) || !opaque.Valid(b.BuildID) || !opaque.Valid(b.HostLifetimeID) || !opaque.Valid(b.ChildLaunchID) || !b.ParentRoot.Valid() || !b.ChatRoot.Valid() || b.ParentRoot == b.ChatRoot || b.ParentRoot.Device != b.ChatRoot.Device || b.ParentRoot.OwnerUID != b.ChatRoot.OwnerUID || s.HeadDigest == ([32]byte{}) || s.LifecycleDigest == ([32]byte{}) || !opaque.Valid(s.BuildID) || !opaque.Valid(s.HostLifetimeID) || !opaque.Valid(s.ChildLaunchID) || s.HostLifetimeID == b.HostLifetimeID || s.ChildLaunchID == b.ChildLaunchID || s.Next.ProfileID != b.ProfileID || !opaque.Valid(s.Next.BackendGeneration) || s.Next.BackendGeneration == b.BackendGeneration {
		return nil, EmptyRefused
	}
	h := o.Head
	if h.Record == nil || validator == nil || h.Digest != s.HeadDigest || !h.EmptyRetirementChain || validator.Validate(handoff.CopyRecord(*h.Record)) != nil || h.Record.Stage != handoff.Consumed || h.Record.Consumption == nil || h.Record.Consumption.NextBinding != b || h.Record.Consumption.Next != o.Scope || o.Scope != (journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}) || o.Root != b.ChatRoot || o.LifecycleDigest != s.LifecycleDigest || o.WriteCount != 0 || o.TurnCount != 0 || o.RetirementPresent || o.ResultCount != 0 || o.ResultsRoot != b.ChatRoot || !o.ResultsStorageRoot.Valid() || o.ResultsStorageRoot == b.ChatRoot || o.ResultsStorageRoot.Device != b.ChatRoot.Device || o.ResultsStorageRoot.OwnerUID != b.ChatRoot.OwnerUID {
		return nil, EmptyRefused
	}
	// Preserve incarnation tombstones and refuse reuse even from an earlier
	// empty cycle. A current empty snapshot does not erase historical identity.
	if !incarnations(o.Incarnations, b.BackendGeneration, s.Next.BackendGeneration) {
		return nil, EmptyRefused
	}
	return &EmptyRecoveryPlan{Selection: s, ArchiveName: "chat-retired-" + s.OperationID}, nil
}

// incarnations reports whether the used backend generations are a bounded list
// of distinct identifiers that ends with the current one and lacks the next.
func incarnations(used []string, current, next string) bool {
	if len(used) == 0 || len(used) > 4096 || used[len(used)-1] != current {
		return false
	}
	seen := make(map[string]bool, len(used))
	for _, generation := range used {
		if !opaque.Valid(generation) || seen[generation] || generation == next {
			return false
		}
		seen[generation] = true
	}
	return true
}
