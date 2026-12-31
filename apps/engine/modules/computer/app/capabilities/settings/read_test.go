package settings

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

func slotFor(t *testing.T, s *Capability) delivery.Snapshot {
	t.Helper()
	read := s.Read(context.Background(), scope)
	if read.Status != "ok" {
		t.Fatal(read)
	}
	return read.Snapshot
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
			s.Cut(context.Background())
		}()
		<-latched
	}}
	read := s.Read(context.Background(), scope)
	<-cut
	if read.Status != "unavailable" {
		t.Fatal("a slot of a fenced writer", read.Status)
	}
}
