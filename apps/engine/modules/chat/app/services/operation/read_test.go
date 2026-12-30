package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestReadAnswersWhatIsStored(t *testing.T) {
	d := profile(t)
	s, kept := d.process()
	result, err := s.Read(background, ReadQuery{})
	must(t, err)
	if result.Found || result.Record != (operation.Record{}) {
		t.Fatal(result)
	}
	gone, cancel := context.WithCancel(background)
	cancel()
	if _, err := s.Read(gone, ReadQuery{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	kept.loaded = func() error { return repo.ErrOperationUnsafe }
	if _, err := s.Read(background, ReadQuery{}); !errors.Is(err, errUnsafe) {
		t.Fatal(err)
	}
}
