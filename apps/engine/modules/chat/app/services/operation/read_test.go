package operation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestReadAnswersWhatIsStored(t *testing.T) {
	d := profile(t)
	s, kept := d.process()
	result, err := s.Read(background, service.ReadQuery{})
	must(t, err)
	if result.Found || result.Record != (operation.Record{}) {
		t.Fatal(result)
	}
	gone, cancel := context.WithCancel(background)
	cancel()
	if _, err := s.Read(gone, service.ReadQuery{}); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := s.Read(background, service.ReadQuery{Journal: operation.Journal{Attempt: "x"}}); !errors.Is(err, operation.ErrValue) {
		t.Fatal(err)
	}
	kept.loaded = func() error { return repo.ErrOperationUnsafe }
	if _, err := s.Read(background, service.ReadQuery{}); !errors.Is(err, service.ErrUnsafe) {
		t.Fatal(err)
	}
}
