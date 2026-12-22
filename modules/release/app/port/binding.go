package port

import (
	"context"

	release "github.com/legrch/farol/modules/release/domain"
)

// SlotBindingDecision classifies only this immutable publication. Confirmation
// grants no update admission, helper readiness or installation acceptance.
type SlotBindingDecision uint8

const (
	SlotBindingConfirmed SlotBindingDecision = iota + 1
	SlotBindingRefused
	SlotBindingUnknown
)

type SlotBindingResult struct {
	Decision SlotBindingDecision
	Code     string
}

// SlotBindingPublisher retains uncertainty after any possibly effective call.
// Caller cancellation never authorizes replay or removal of an existing record.
type SlotBindingPublisher interface {
	Publish(context.Context, []byte) (SlotBindingResult, error)
}

// SlotBindingFactory builds a publisher over the caller's operation directory
// handle D. The publisher borrows the handle and never closes it; a factory
// that fails publishes nothing.
type SlotBindingFactory[D any, P SlotBindingPublisher] func(D) (P, error)

// HelperSlotBinding is the already validated request's immutable operation-slot
// value. Encoding it observes no directory and grants no publication authority.
type HelperSlotBinding struct {
	OperationID, InstallLocation string
	Source, Target               release.HelperBuild
}

// HelperSlotBindingCodec preserves the existing sorted compact ASCII JSON and
// trailing newline, bounded to 8192 bytes. Composition supplies a trusted,
// non-panicking, non-typed-nil codec; returned bytes are independently captured.
type HelperSlotBindingCodec interface {
	SlotBinding(HelperSlotBinding) ([]byte, error)
}
