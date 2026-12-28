package authority

import (
	"context"
	"errors"
	"testing"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

type held struct {
	state   journal.Custody
	readErr error
}

func (h held) TransitionStatus(context.Context) (journal.Custody, error) { return h.state, h.readErr }

func TestARecordedFolderChangeIsPending(t *testing.T) {
	entry := func(id string, phase journal.Phase) journal.Entry {
		return journal.Entry{Request: journal.Request{OperationID: id}, Phase: phase}
	}
	discharged := entry("a", journal.Intent)
	discharged.DischargedBy = "b"
	custody := func(restricted, present bool, delivery string, entries ...journal.Entry) held {
		return held{state: journal.Custody{Present: present, Restricted: restricted, Delivery: delivery,
			Journal: journal.Journal{Entries: entries}}}
	}
	unreadable := errors.New("unreadable")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, row := range map[string]struct {
		ctx     context.Context
		custody held
		pending bool
		failed  error
	}{
		"none":           {custody: custody(false, true, "not_recorded")},
		"absent":         {custody: custody(false, false, "not_recorded")},
		"restricted":     {custody: custody(true, true, "not_recorded"), pending: true},
		"recorded":       {custody: custody(false, true, "not_recorded", entry("a", journal.Intent)), pending: true},
		"committed":      {custody: custody(false, true, "not_recorded", entry("a", journal.Committed))},
		"settled":        {custody: custody(false, true, "not_recorded", discharged, entry("b", journal.Refused))},
		"one of many":    {custody: custody(false, true, "not_recorded", discharged, entry("b", journal.Refused), entry("c", journal.WithdrawIntent)), pending: true},
		"two recorded":   {custody: custody(true, true, "not_recorded", entry("a", journal.Intent), entry("b", journal.Prepared)), pending: true, failed: errContinuity},
		"delivery claim": {custody: custody(false, true, "recorded"), pending: true, failed: errContinuity},
		"unreadable":     {custody: held{readErr: unreadable}, pending: true, failed: unreadable},
		"ended context":  {ctx: ended, custody: custody(false, true, "not_recorded"), pending: true, failed: errContinuity},
	} {
		ctx := row.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		pending, err := pendingContinuity(ctx, row.custody)
		if pending != row.pending || err != row.failed {
			t.Error(name, pending, err)
		}
	}
}

func TestNoCustodyOrContextIsPending(t *testing.T) {
	for name, call := range map[string]func() (bool, error){
		"no custody": func() (bool, error) { return pendingContinuity(context.Background(), nil) },
		"no context": func() (bool, error) { return pendingContinuity(nil, held{}) },
	} {
		if pending, err := call(); !pending || err != errContinuity {
			t.Error(name, pending, err)
		}
	}
}
