package settings

import (
	"testing"
	"testing/synctest"
)

func TestShowRecoveryWakesWatchWithoutSaving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		doc := verified(t).With("setup.connect.outcomeUnknown", true)
		s, w := open(t, doc)
		before := s.Snapshot(t.Context())
		bare := before.Assessment.Recovery
		if bare == nil || bare.TunnelID != nil {
			t.Fatal("restart", bare)
		}
		tunnel := "tunnel_next"
		named := *bare
		named.TunnelID = &tunnel
		stale := named
		stale.Generation++
		s.ShowRecovery(&stale)
		s.ShowRecovery(bare)
		if s.Snapshot(t.Context()).Sequence != before.Sequence {
			t.Fatal("published an invisible change")
		}
		s.ShowRecovery(&named)
		named.Revision++
		tunnel = "other"
		shown := s.Snapshot(t.Context())
		if shown.Sequence != before.Sequence+1 || *shown.Assessment.Recovery.TunnelID != "tunnel_next" {
			t.Fatal(shown)
		}
		s.ShowRecovery(shown.Assessment.Recovery)
		waiting := make(chan *Awaited, 1)
		go func() { waiting <- s.Watch(t.Context(), shown.Sequence) }()
		synctest.Wait()
		s.ShowRecovery(nil)
		s.ShowRecovery(nil)
		synctest.Wait()
		select {
		case next := <-waiting:
			if next.Sequence != shown.Sequence+1 || !bare.Same(next.Assessment.Recovery) || next.Document != before.Document ||
				s.Snapshot(t.Context()).Sequence != next.Sequence || len(w.asked) != 0 {
				t.Fatal(next, w.asked)
			}
		default:
			t.Fatal("a reader still waits")
		}
	})
}

// A recovery shown between a change and its answer belongs to the number that
// the answer then carries.
func TestAnAnswerIsRestatedWhole(t *testing.T) {
	s, _ := open(t, verified(t).With("setup.connect.outcomeUnknown", true))
	for name, restate := range map[string]func(Outcome) Outcome{
		"judged":     s.judged,
		"taken back": func(o Outcome) Outcome { return s.takenBack(0, o) },
	} {
		earlier := s.done()
		earlier.SourceChanged = true
		named := *s.Snapshot(t.Context()).Assessment.Recovery
		named.TunnelID = &name
		s.ShowRecovery(&named)
		got, now := restate(earlier), s.Snapshot(t.Context())
		if got.Sequence != now.Sequence || got.Sequence == earlier.Sequence || !got.Assessment.Recovery.Same(now.Assessment.Recovery) || !got.SourceChanged || got.Status != Done {
			t.Fatal(name, got.Sequence, now.Sequence, got.Assessment.Recovery)
		}
	}
}
