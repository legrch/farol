package store

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/install"
)

// SlotBindingPublisher retains uncertainty after any possibly effective call.
// Caller cancellation never authorizes replay or removal of an existing record.
type SlotBindingPublisher interface {
	Publish(context.Context, []byte) (install.SlotBindingResult, error)
}

// SlotBindingFactory builds a publisher over the caller's operation directory
// handle D. The publisher borrows the handle and never closes it; a factory
// that fails publishes nothing.
type SlotBindingFactory[D any, P SlotBindingPublisher] func(D) (P, error)
