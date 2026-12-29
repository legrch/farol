package execution_test

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestExpiryReissueNewTurnAndReconnectKeepOneCeiling(t *testing.T) {
	f := newFixture(t)
	before := f.ceiling.Participant.Grant.ExpiresAt
	f.clock.advance(2 * time.Second)
	for i := 0; i < 3; i++ {
		if i == 1 {
			f.tasks.update(func(b *authority.Binding) { b.TurnID = "turn-2" })
		}
		if i == 2 {
			var err error
			f.service, err = executionsvc.New(f.access, f.tasks, f.clock, f.ceiling)
			if err != nil {
				t.Fatal(err)
			}
		}
		l := lease(t, f, authority.Read)
		if !l.Deadline().Equal(f.clock.Now().Add(15*time.Second)) || !authority.SameParticipantCeiling(l.Participant(), f.ceiling.Participant) {
			t.Fatal("renewed/widened ceiling incorrectly")
		}
		if err := observe(l); err != nil {
			t.Fatal(err)
		}
		f.clock.advance(2 * time.Second)
	}
	var stored time.Time
	err := f.access.WithSnapshot(context.Background(), "main", func(v port.AccessSnapshot) error { stored = v.Participant.Grant.ExpiresAt; return nil })
	if err != nil || !stored.Equal(before) {
		t.Fatal("durable participant TTL changed")
	}
}
