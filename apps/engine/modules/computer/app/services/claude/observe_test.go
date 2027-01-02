package claude

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
)

func TestObserveWaitsForChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		before := f.state()
		got := make(chan claude.State, 1)
		go func() {
			result, err := f.service.ObserveClaude(t.Context(), ObserveClaudeQuery{Generation: before.Generation})
			if err == nil {
				got <- result.State
			}
		}()
		synctest.Wait()
		if len(got) != 0 {
			t.Fatal("observation repeated a generation")
		}
		f.barrier = "open"
		go f.reconcile()
		synctest.Wait()
		if next := <-got; next.Phase != claude.Starting || next.Generation <= before.Generation {
			t.Fatal("missed the start", next)
		}
		close(f.release)
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := f.service.ObserveClaude(ctx, ObserveClaudeQuery{Generation: f.state().Generation}); err != context.Canceled {
			t.Fatal("waiting read ignored cancellation", err)
		}
	})
}
