//go:build darwin

package recovery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// Preservation refuses before any effect without its context, rechecks and
// exact plan; its effects are pinned by the boot native preparation tests.
func TestPreserveRefusesBeforeAnyEffect(t *testing.T) {
	ok := func() error { return nil }
	rechecks := store.RecoveryRechecks{Handoff: ok, Lifecycle: ok, Results: ok}
	in := store.EmptyRecoveryInput{Selection: store.EmptyRecoverySelection{OperationID: "op"}}
	v := store.EmptyRecoveryInspection{Plan: store.EmptyRecoveryPlan{Selection: in.Selection}}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	changed := errors.New("changed")
	for name, c := range map[string]struct {
		ctx      context.Context
		v        store.EmptyRecoveryInspection
		rechecks store.RecoveryRechecks
	}{
		"cancelled":         {cancelled, v, rechecks},
		"no rechecks":       {context.Background(), v, store.RecoveryRechecks{}},
		"other selection":   {context.Background(), store.EmptyRecoveryInspection{}, rechecks},
		"handoff changed":   {context.Background(), v, store.RecoveryRechecks{Handoff: func() error { return changed }, Lifecycle: ok, Results: ok}},
		"lifecycle changed": {context.Background(), v, store.RecoveryRechecks{Handoff: ok, Lifecycle: func() error { return changed }, Results: ok}},
		"results changed":   {context.Background(), v, store.RecoveryRechecks{Handoff: ok, Lifecycle: ok, Results: func() error { return changed }}},
		"absent parent":     {context.Background(), v, rechecks},
	} {
		if p, err := preserve(c.ctx, in, c.v, c.rechecks); p != nil || err != handoff.Refused {
			t.Errorf("%s: preserve = %v, %v", name, p, err)
		}
	}
	if p, err := (Archive{}).Preserve(cancelled, in, v, rechecks); p != nil || err != handoff.Refused {
		t.Fatalf("Archive.Preserve = %v, %v", p, err)
	}
}
