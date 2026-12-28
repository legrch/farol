package recovery

import (
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// InterruptedRetirementSelection pins the original empty retirement whose host
// ACK is known but whose terminal outcome remains unknown. It grants no retry,
// terminal observation, restored owner or CleanRetirement proof.
type InterruptedRetirementSelection struct {
	EmptyRecoverySelection
	OriginalHandoffID string
	ExpectedACKDigest [32]byte
}

// InterruptedRetirementObservation comes from canonical bounded inspectors
// while their existing claims remain held. Retirement is a copied persisted
// write, never a live-owner proof. Enclosing composition owns process closure,
// Computer settlement and preservation of the complete old unknown storage.
type InterruptedRetirementObservation struct {
	EmptyRecoveryObservation
	Retirement *journal.RetirementWrite
}

func interrupted(s InterruptedRetirementSelection) bool {
	b := s.Current
	if s.OperationID == s.OriginalHandoffID {
		return false
	}
	return OperationID(s.OperationID) && opaque.Valid(b.ProfileID) && opaque.Valid(b.BackendGeneration) && opaque.Valid(b.BuildID) && opaque.Valid(b.HostLifetimeID) && opaque.Valid(b.ChildLaunchID) && b.ParentRoot.Valid() && b.ChatRoot.Valid() && b.ParentRoot != b.ChatRoot && b.ParentRoot.Device == b.ChatRoot.Device && b.ParentRoot.OwnerUID == b.ChatRoot.OwnerUID && s.HeadDigest != ([32]byte{}) && s.LifecycleDigest != ([32]byte{}) && opaque.Valid(s.OriginalHandoffID) && s.ExpectedACKDigest == s.HeadDigest && opaque.Valid(s.BuildID) && opaque.Valid(s.HostLifetimeID) && opaque.Valid(s.ChildLaunchID) && s.HostLifetimeID != b.HostLifetimeID && s.ChildLaunchID != b.ChildLaunchID && s.Next.ProfileID == b.ProfileID && opaque.Valid(s.Next.BackendGeneration) && s.Next.BackendGeneration != b.BackendGeneration
}

// SelectInterrupted admits only preservation of the exact selected original incarnation.
// The old ACK and unknown terminal remain unchanged in an archive. A separate
// fresh live owner must produce its own retirement; this plan cannot retire it.
// Native leases, full profile inventory, process closure, Computer preservation
// and effect execution remain prerequisites owned by trusted composition.
func SelectInterrupted(s InterruptedRetirementSelection, o InterruptedRetirementObservation, validator RecordValidator) (*EmptyRecoveryPlan, error) {
	if !interrupted(s) || validator == nil {
		return nil, InterruptedRefused
	}
	b, h := s.Current, o.Head
	scope := journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}
	if h.Record == nil || h.Digest != s.HeadDigest || h.Digest != s.ExpectedACKDigest || !h.EmptyRetirementChain {
		return nil, InterruptedRefused
	}
	r := h.Record
	if validator.Validate(handoff.CopyRecord(*r)) != nil || r.Stage != handoff.Acknowledged || r.Origin != handoff.LiveOwner || r.Publication.Binding != b || r.Publication.HandoffID != s.OriginalHandoffID || r.ACK == nil || r.ACK.Publication != r.Publication || r.Terminal != nil || r.Consumption != nil {
		return nil, InterruptedRefused
	}
	if o.Scope != scope || o.Root != b.ChatRoot || o.LifecycleDigest != s.LifecycleDigest || o.WriteCount != 0 || o.TurnCount != 0 || !o.RetirementPresent || o.Retirement == nil || o.ResultCount != 0 || o.ResultsRoot != b.ChatRoot || !o.ResultsStorageRoot.Valid() || o.ResultsStorageRoot == b.ChatRoot || o.ResultsStorageRoot.Device != b.ChatRoot.Device || o.ResultsStorageRoot.OwnerUID != b.ChatRoot.OwnerUID {
		return nil, InterruptedRefused
	}
	w := o.Retirement
	if w.Scope != scope || w.Root != b.ChatRoot || w.PreviousRevision != 0 || w.Revision != 1 || w.Turns == nil || len(w.Turns) != 0 || !journal.SameRetirement(*w, r.Receipt.Write) || r.Receipt.PublicationDigest != o.LifecycleDigest || r.Publication.ReceiptDigest != o.LifecycleDigest || !incarnations(o.Incarnations, b.BackendGeneration, s.Next.BackendGeneration) {
		return nil, InterruptedRefused
	}
	return &EmptyRecoveryPlan{Selection: s.EmptyRecoverySelection, ArchiveName: "chat-retired-" + s.OperationID}, nil
}
