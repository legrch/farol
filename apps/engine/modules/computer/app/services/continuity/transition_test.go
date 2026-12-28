package continuity

import (
	"context"
	"errors"
	"testing"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

func TestARecordedFolderChangeIsPending(t *testing.T) {
	for name, row := range map[string]struct {
		custody custody
		pending bool
		failed  bool
	}{
		"none":       {custody: custody{state: custodyOf(false, true)}},
		"restricted": {custody: custody{state: custodyOf(true, true)}, pending: true},
		"recorded":   {custody: custody{state: custodyOf(false, true, entry("a", journal.Intent))}, pending: true},
		"unreadable": {custody: custody{readErr: errors.New("unreadable")}, pending: true, failed: true},
	} {
		service, err := New(&row.custody)
		if err != nil {
			t.Fatal(err)
		}
		pending, err := Transitions{Continuity: service}.Pending(context.Background())
		if pending != row.pending || (err != nil) != row.failed {
			t.Error(name, pending, err)
		}
	}
}
