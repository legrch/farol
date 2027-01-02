package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// A recovery that waits for another change of the registry when the seal comes
// begins no write after it.
func TestARecoverySealedAtTheGateWritesNothing(t *testing.T) {
	w, kept := keeping(t, 1)
	kept.found = capabilityport.ContextRecovery{
		Restored: true,
		Shown:    map[string]conversation.ContextSummary{w.read().Tasks[0].ID: reported},
	}
	held, sealed := w.s.parts.Gate, make(chan error, 1)
	kept.during = func(ctx context.Context) {
		w.s.parts.Gate = passing{held, func() {
			go func() {
				_, err := w.s.SealContexts(background, SealContextsCommand{})
				sealed <- err
			}()
			<-ctx.Done()
		}}
	}
	saves := w.disk.saves
	if _, err := w.s.RecoverContexts(background, RecoverContextsCommand{}); !errors.Is(err, ErrUnavailable) || w.disk.saves != saves {
		t.Fatal(err, w.disk.saves-saves)
	}
	if err := <-sealed; err != nil {
		t.Fatal(err)
	}
}

// passing is a gate at which something happens before it is taken.
type passing struct {
	gate.Gate
	before func()
}

func (g passing) Lock() {
	g.before()
	g.Gate.Lock()
}

func TestTheSealEndsAndJoinsWhatIsUnderWay(t *testing.T) {
	w, kept := keeping(t, 1)
	kept.found = capabilityport.ContextRecovery{Restored: true}
	entered, release := make(chan struct{}), make(chan struct{})
	kept.during = func(ctx context.Context) {
		close(entered)
		<-ctx.Done()
		<-release
	}
	saves := w.disk.saves
	answered := make(chan error, 1)
	go func() {
		_, err := w.s.RecoverContexts(background, RecoverContextsCommand{})
		answered <- err
	}()
	<-entered
	bound, stop := context.WithCancel(background)
	stop()
	// A call that has not returned is not closed.
	if _, err := w.s.SealContexts(bound, SealContextsCommand{}); err == nil {
		t.Fatal("sealed over a call under way")
	}
	close(release)
	for range 2 {
		if _, err := w.s.SealContexts(background, SealContextsCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-answered; !errors.Is(err, ErrUnavailable) || w.disk.saves != saves {
		t.Fatal(err, w.disk.saves-saves)
	}
	_, recovered := w.s.RecoverContexts(background, RecoverContextsCommand{})
	_, deleted := w.s.DeleteContext(background, DeleteContextCommand{ID: "gone"})
	if !errors.Is(recovered, ErrUnavailable) || !errors.Is(deleted, ErrUnavailable) || len(kept.asked) != 1 || len(kept.deleted) != 0 {
		t.Fatal(recovered, deleted, kept.asked, kept.deleted)
	}
	var absent *Service
	if _, err := absent.SealContexts(background, SealContextsCommand{}); err != nil {
		t.Fatal("no service, nothing to close")
	}
}
