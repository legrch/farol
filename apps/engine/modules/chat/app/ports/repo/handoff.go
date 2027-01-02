package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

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
	HandoffHistoryStore
	// HandoffGuard supplies dedicated service serialization, not the live origin gate.
	HandoffGuard() owner.Gate
	// DigestHandoff is deterministic, bounded and performs no IO or origin reentry.
	DigestHandoff(handoff.Record) ([32]byte, error)
	// FenceHandoffs makes late/lost caller outcomes sticky across repository lifetimes.
	// It is one-shot; failure grants no retry or alternate storage.
	FenceHandoffs(context.Context) error
	LoadHandoff(context.Context) (*handoff.Head, error)
	PublishHandoff(context.Context, HandoffParams) (*handoff.Head, error)
	// PrepareHandoff compares exact prior bytes as Publish does and durably writes a
	// Terminated transition as a provisional step, without completing it.
	PrepareHandoff(context.Context, HandoffParams) (HandoffPreparation, error)
}

type HandoffParams struct {
	// PriorDigest is the digest the record must follow: that of the head it was
	// derived from.
	PriorDigest [32]byte
	Record      handoff.Record
}

// HandoffPreparation is one provisional Terminated step. Until it is finalized
// every reader of the store, in this process or any later one, refuses it as
// unknown. Exactly one of Finalize and Abandon settles it; neither is retried.
type HandoffPreparation interface {
	// Finalize completes the step over the still unchanged prefix and returns
	// its durable head. Any failure leaves the store unknown.
	Finalize(context.Context) (*handoff.Head, error)
	// Abandon releases the step incomplete and fences the store.
	Abandon(context.Context) error
}
