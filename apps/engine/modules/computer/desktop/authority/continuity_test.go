package authority

import (
	"context"
	"errors"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/continuity"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

type custody struct {
	state journal.Custody
	err   error
}

func (c custody) TransitionStatus(context.Context) (journal.Custody, error) { return c.state, c.err }
func (c custody) CurrentContinuityQualified(context.Context) error          { return nil }

func TestARecordedFolderChangeIsPending(t *testing.T) {
	held := func(restricted bool, entries ...journal.Entry) journal.Custody {
		return journal.Custody{Present: true, Restricted: restricted, Delivery: "not_recorded",
			Journal: journal.Journal{Entries: entries}}
	}
	open := journal.Entry{Request: journal.Request{OperationID: "a"}, Phase: journal.Intent}
	for name, row := range map[string]struct {
		custody custody
		pending bool
		failed  bool
	}{
		"none":       {custody: custody{state: held(false)}},
		"restricted": {custody: custody{state: held(true)}, pending: true},
		"recorded":   {custody: custody{state: held(false, open)}, pending: true},
		"unreadable": {custody: custody{err: errors.New("unreadable")}, pending: true, failed: true},
	} {
		service, err := app.New(row.custody)
		if err != nil {
			t.Fatal(err)
		}
		pending, err := Continuity{Continuity: service}.Pending(context.Background())
		if pending != row.pending || (err != nil) != row.failed {
			t.Error(name, pending, err)
		}
	}
}
