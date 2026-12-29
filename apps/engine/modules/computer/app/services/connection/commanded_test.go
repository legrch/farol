package connection

import (
	"context"
	"testing"
	"time"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestNothingIsStartedForACallerThatLeftDuringTheWithdrawal(t *testing.T) {
	ctx, leave := context.WithCancel(context.Background())
	w := &world{run: runSkipped, folders: fine(), looking: leave}
	if _, err := serve(t, w).Launch(ctx, LaunchCommand{MayStart: true}); err != nil {
		t.Fatal(err)
	}
	if w.asked.Settled {
		t.Fatal("a start was allowed")
	}
}

// A command that checks holds the slot and is served until its answer: what it
// found failed is followed up once, after both, and by the timer where the word
// of the answer is lost.
func TestAFailedSampleIsFollowedUpOnceTheCommandIsOver(t *testing.T) {
	ctx := context.Background()
	exited := JudgeCommand{Sample: connector.HealthSample{Runtime: "run", Seen: connector.ObserveTunnel("run", true, true)}}
	begin := func(t *testing.T) (*world, *Service) {
		w := &world{document: runs("ready"), busy: true, configuring: true}
		s := serve(t, w)
		for range 2 {
			if got, err := s.Judge(ctx, exited); err != nil || got.Refused != "CONNECTOR_TUNNEL_EXITED" {
				t.Fatal(got, err)
			}
		}
		return w, s
	}
	answered := func(t *testing.T, s *Service, want int, when string) {
		t.Helper()
		if _, err := s.Commanded(ctx, CommandedCommand{Answered: true}); err != nil || s.begunChecks() != want {
			t.Fatalf("%s: %v, %d checks", when, err, s.begunChecks())
		}
	}
	t.Run("answered", func(t *testing.T) {
		w, s := begin(t)
		answered(t, s, 0, "another command, while the slot is held")
		w.set(func() { w.busy = false })
		answered(t, s, 0, "another command, while this one is served")
		w.set(func() { w.configuring = false })
		answered(t, s, 1, "over")
		w.reports <- nil
		until(t, s, 0)
		answered(t, s, 0, "nothing more is owed")
	})
	t.Run("the word is lost", func(t *testing.T) {
		w, s := begin(t)
		w.set(func() { w.busy, w.configuring = false, false })
		w.times <- time.Time{}
		w.reports <- nil
		until(t, s, 0)
		answered(t, s, 0, "the timer's check was the owed one")
	})
	t.Run("closed", func(t *testing.T) {
		w, s := begin(t)
		if _, err := s.Close(ctx, CloseCommand{}); err != nil {
			t.Fatal(err)
		}
		w.set(func() { w.busy, w.configuring = false, false })
		answered(t, s, 0, "after the close")
	})
}
