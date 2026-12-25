//go:build !darwin && !linux

package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestUnsupportedPlatformNeverOpensOrInspects(t *testing.T) {
	ctx, roots, scope := context.Background(), Roots{}, journal.Scope{}
	refused := func(name string, absent bool, err error) {
		t.Helper()
		var failure *Failure
		if !absent || !errors.As(err, &failure) || failure.Code != Unavailable || failure.OutcomeUnknown {
			t.Fatalf("%s: absent=%v %v", name, absent, err)
		}
	}
	disk, err := openDisk(ctx, roots)
	refused("open", disk == nil, err)
	refused("visit", true, withClosedInspection(ctx, roots, scope, func(ClosedInspection) error {
		t.Fatal("visited")
		return nil
	}))
	closed, err := acquireClosedInspection(ctx, roots, scope)
	refused("closed", closed == nil, err)
	interrupted, err := acquireInterruptedRetirementInspection(ctx, roots, scope)
	refused("interrupted", interrupted == nil, err)
	terminated, err := acquireTerminatedRetirementInspection(ctx, roots, scope)
	refused("terminated", terminated == nil, err)
	acknowledged, err := acquireAcknowledgedInspection(ctx, roots, handoff.Binding{}, "handoff")
	refused("acknowledged", acknowledged == nil, err)
	preserved, err := acquirePreservationInspection(ctx, roots, scope)
	refused("preservation", preserved == nil, err)
}
