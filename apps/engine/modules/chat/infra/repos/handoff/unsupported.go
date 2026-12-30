//go:build !darwin && !linux

package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func openDisk(context.Context, Roots) (storage, error) { return nil, fail(Unavailable, false) }

func acquireAcknowledgedInspection(context.Context, Roots, handoff.Binding, string) (*AcknowledgedLease, error) {
	return nil, fail(Unavailable, false)
}
