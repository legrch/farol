package update

import (
	"context"
	"errors"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestACallerThatGivesUpCancelsNothing(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.offered()
	p := f.call(f.download)
	p.cancel()
	err := p.result()
	for _, own := range []error{ErrUnavailable, ErrClosed, ErrFailed, ErrUnconfirmed, ErrOccupied} {
		if errors.Is(err, own) {
			t.Fatalf("giving up reads as an answer of the service: %v", err)
		}
	}
	if !errors.Is(err, context.Canceled) || f.status().Pending != 0 {
		t.Fatalf("gave up %v, pending %d", err, f.status().Pending)
	}
	f.reply(rules.Publish, rules.Done{})
	f.reply(rules.Transfer, rules.Staged{Package: staged})
	f.reply(rules.Retain, rules.Done{})
	f.reply(rules.Publish, rules.Done{})
	if f.status().View.Phase != rules.Ready {
		t.Fatalf("view %+v", f.status().View)
	}
}

func TestACallerThatAlreadyGaveUpStartsNothing(t *testing.T) {
	f := setup(t, rules.Ports{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.initialize(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("initialize %v", err)
	}
	f.nothing()
}

func TestACompletionBeatsTheCancellationItArrivedWith(t *testing.T) {
	f := setup(t, rules.Ports{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 64 {
		done := make(chan rules.Completion, 1)
		done <- rules.Completion{Call: 1, Code: "kept"}
		completion, err := f.service.await(ctx, 1, done)
		if err != nil || completion.Code != "kept" {
			t.Fatalf("completion %+v %v", completion, err)
		}
	}
}

func TestOnlyAFailedCompletionIsAnError(t *testing.T) {
	for _, tc := range []struct {
		completion rules.Completion
		want       error
	}{
		{rules.Completion{}, nil},
		{rules.Completion{Failed: true}, ErrFailed},
		{rules.Completion{Failed: true, Code: "UPDATE_NOTICE_OUTCOME_UNKNOWN"}, ErrUnconfirmed},
	} {
		if got := failure(tc.completion); got != tc.want {
			t.Fatalf("%+v: %v", tc.completion, got)
		}
	}
}
