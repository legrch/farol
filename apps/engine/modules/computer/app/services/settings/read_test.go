package settings

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func slot(t *testing.T, s *Service) rules.Slot {
	t.Helper()
	read, err := s.Read(context.Background(), ReadQuery{Scope: scope})
	if err != nil || read.Status != "ok" {
		t.Fatal(read, err)
	}
	return read.Slot
}

// A writer marked lost keeps no document, however late the adoption comes.
func TestALostWriterAdoptsNothing(t *testing.T) {
	s, w := open(t, verified(t))
	current := w.file
	s.lose()
	s.adopt(current)
	if s.current() != nil {
		t.Fatal("a fenced writer adopted a document")
	}
}

func TestAReadCutWhileItLoadsAnswersNothing(t *testing.T) {
	s, w := open(t, verified(t))
	latched := w.latches()
	cut := make(chan struct{})
	w.on = map[string]func(){"load": func() {
		go func() {
			defer close(cut)
			_, _ = s.Cut(context.Background(), CutCommand{})
		}()
		<-latched
	}}
	read, err := s.Read(context.Background(), ReadQuery{Scope: scope})
	<-cut
	if err != nil || read.Status != "unavailable" {
		t.Fatal("a slot of a fenced writer", read.Status, err)
	}
}
