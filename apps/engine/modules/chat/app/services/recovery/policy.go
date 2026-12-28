// Package recovery selects a bounded empty-storage maintenance operation.
// It never manufactures retirement, restores a handle or authorizes provider IO.
package recovery

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

type Code string

func (c Code) Error() string { return string(c) }

const Refused Code = "CHAT_EMPTY_RECOVERY_REFUSED"

func operation(s string) bool {
	if len(s) != 36 {
		return false
	}
	for n, c := range s {
		if n == 8 || n == 13 || n == 18 || n == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !(c >= 'a' && c <= 'f' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// Select compares a previously selected exact failed incarnation with current
// canonical observations. Its success is only one prerequisite: native locks,
// process absence, enclosing profile lease, Computer settlement and durable
// preservation are still required before an effect. Historical terminal/ACK
// fields do not establish the closure of the consumed successor.
func Select(s domainrecovery.EmptyRecoverySelection, o capability.EmptyRecoveryObservation, validator capability.EmptyRecoveryRecordValidator) (*domainrecovery.EmptyRecoveryPlan, error) {
	b := s.Current
	if !operation(s.OperationID) || !opaque.Valid(b.ProfileID) || !opaque.Valid(b.BackendGeneration) || !opaque.Valid(b.BuildID) || !opaque.Valid(b.HostLifetimeID) || !opaque.Valid(b.ChildLaunchID) || !b.ParentRoot.Valid() || !b.ChatRoot.Valid() || b.ParentRoot == b.ChatRoot || b.ParentRoot.Device != b.ChatRoot.Device || b.ParentRoot.OwnerUID != b.ChatRoot.OwnerUID || s.HeadDigest == ([32]byte{}) || s.LifecycleDigest == ([32]byte{}) || !opaque.Valid(s.BuildID) || !opaque.Valid(s.HostLifetimeID) || !opaque.Valid(s.ChildLaunchID) || s.HostLifetimeID == b.HostLifetimeID || s.ChildLaunchID == b.ChildLaunchID || s.Next.ProfileID != b.ProfileID || !opaque.Valid(s.Next.BackendGeneration) || s.Next.BackendGeneration == b.BackendGeneration {
		return nil, Refused
	}
	h := o.Head
	if h.Record == nil || validator == nil || h.Digest != s.HeadDigest || !h.EmptyRetirementChain || validator.Validate(copyRecord(*h.Record)) != nil || h.Record.Stage != handoff.Consumed || h.Record.Consumption == nil || h.Record.Consumption.NextBinding != b || h.Record.Consumption.Next != o.Scope || o.Scope != (domainjournal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}) || o.Root != b.ChatRoot || o.LifecycleDigest != s.LifecycleDigest || o.WriteCount != 0 || o.TurnCount != 0 || o.RetirementPresent || o.ResultCount != 0 || o.ResultsRoot != b.ChatRoot || !o.ResultsStorageRoot.Valid() || o.ResultsStorageRoot == b.ChatRoot || o.ResultsStorageRoot.Device != b.ChatRoot.Device || o.ResultsStorageRoot.OwnerUID != b.ChatRoot.OwnerUID {
		return nil, Refused
	}
	// Preserve incarnation tombstones and refuse reuse even from an earlier
	// empty cycle. A current empty snapshot does not erase historical identity.
	if len(o.Incarnations) == 0 || len(o.Incarnations) > 4096 || o.Incarnations[len(o.Incarnations)-1] != b.BackendGeneration {
		return nil, Refused
	}
	seen := make(map[string]bool, len(o.Incarnations))
	for _, generation := range o.Incarnations {
		if !opaque.Valid(generation) || seen[generation] || generation == s.Next.BackendGeneration {
			return nil, Refused
		}
		seen[generation] = true
	}
	return &domainrecovery.EmptyRecoveryPlan{Selection: s, ArchiveName: "chat-retired-" + s.OperationID}, nil
}

// Planner lends Select to another recovery as its port.
type Planner struct{}

var _ capability.EmptyRecoveryPlanner = Planner{}

// Select applies the package's Select unchanged.
func (Planner) Select(s domainrecovery.EmptyRecoverySelection, o capability.EmptyRecoveryObservation, validator capability.EmptyRecoveryRecordValidator) (*domainrecovery.EmptyRecoveryPlan, error) {
	return Select(s, o, validator)
}

func copyRecord(r handoff.Record) handoff.Record {
	r.Receipt.Write = domainjournal.CopyRetirement(r.Receipt.Write)
	if r.ACK != nil {
		a := *r.ACK
		r.ACK = &a
	}
	if r.Terminal != nil {
		t := *r.Terminal
		if t.ExitCode != nil {
			n := *t.ExitCode
			t.ExitCode = &n
		}
		r.Terminal = &t
	}
	if r.Consumption != nil {
		c := *r.Consumption
		r.Consumption = &c
	}
	return r
}
