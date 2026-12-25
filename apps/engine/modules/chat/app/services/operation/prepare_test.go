package operation_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestADeepTestIsPreparedOnlyWhileItsHistoryHasRoom(t *testing.T) {
	full := operation.History{Bytes: operation.HistoryBytes}
	for name, history := range map[string]func() (operation.History, error){
		"full":       func() (operation.History, error) { return full, nil },
		"unreadable": func() (operation.History, error) { return operation.History{}, repo.ErrOperationCorrupt },
	} {
		d := profile(t)
		s, kept := d.opened()
		kept.history = history
		err := prepare(s, deep, one)
		if !errors.Is(err, service.ErrHistory) || d.file(deep) != "" || !slices.Equal(kept.calls, []string{"history"}) {
			t.Error(name, err, kept.calls)
		}
		// The shared journal has no history.
		kept.calls = nil
		must(t, prepare(s, shared, one))
		if !slices.Equal(kept.calls, []string{"load", "save"}) {
			t.Error(name, kept.calls)
		}
	}
}

func TestAPreparedAnswerHasTheStoredRecord(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	result, err := s.Prepare(background, service.PrepareCommand{Journal: deep, ID: one, Kind: operation.Readonly})
	must(t, err)
	want := operation.Record{ID: one, Kind: operation.Readonly, Phase: operation.Prepared, Created: d.clock.at, Updated: d.clock.at}
	if result.Record != want {
		t.Fatal(result.Record)
	}
}
