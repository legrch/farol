package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/owner"
)

type HandoffHead struct {
	Record *handoff.Record
	Digest [32]byte
	// EmptyRetirementChain is derived from the complete validated prefix ending
	// at this exact Record/Digest, including its retirement. It is false without
	// a record. It is neither persisted nor origin/host-drain proof.
	EmptyRetirementChain bool
}

// HandoffRules are the handoff owner's canonical record rules. The composition
// root gives them to the store, which judges no record or transition itself.
type HandoffRules interface {
	// Validate accepts one closed persisted record.
	Validate(handoff.Record) error
	// ValidateTransition accepts only the adjacent durable step after previous,
	// which has previousDigest.
	ValidateTransition(previous *handoff.Record, previousDigest [32]byte, next handoff.Record) error
}

// HandoffStore is the consumer-owned persistence seam. Publish compares exact
// prior bytes and durably publishes one transition; it never retries. A nil,
// mismatched, late or errored reply is uncertain, not permission to repeat.
// Load returns an empty head only for a qualified never-used store. Existing
// incomplete/unknown records must fail closed across process boundaries.
// Load and Publish derive EmptyRetirementChain from that same validated head.
// The Terminated transition is published only through Prepare: Publish refuses
// it, because it is complete only once the host has confirmed its reply.
// Append and read independently refuse a cross-build consumption unless its
// current receipt and every retirement in the preceding prefix are empty.
// Boot injects the native adapter at the exact approved physical roots; a memory
// fixture is not native authority. Store IO occurs outside the origin's gate.
type HandoffStore interface {
	// Guard supplies dedicated service serialization, not the live origin gate.
	Guard() owner.Gate
	// Digest is deterministic, bounded and performs no IO or origin reentry.
	Digest(handoff.Record) ([32]byte, error)
	// Fence makes late/lost caller outcomes sticky across repository lifetimes.
	// It is one-shot; failure grants no retry or alternate storage.
	Fence(context.Context) error
	Load(context.Context) (*HandoffHead, error)
	Publish(context.Context, [32]byte, handoff.Record) (*HandoffHead, error)
	// Prepare compares exact prior bytes as Publish does and durably writes a
	// Terminated transition as a provisional step, without completing it.
	Prepare(context.Context, [32]byte, handoff.Record) (HandoffPreparation, error)
}

// HandoffPreparation is one provisional Terminated step. Until it is finalized
// every reader of the store, in this process or any later one, refuses it as
// unknown. Exactly one of Finalize and Abandon settles it; neither is retried.
type HandoffPreparation interface {
	// Finalize completes the step over the still unchanged prefix and returns
	// its durable head. Any failure leaves the store unknown.
	Finalize(context.Context) (*HandoffHead, error)
	// Abandon releases the step incomplete and fences the store.
	Abandon(context.Context) error
}
