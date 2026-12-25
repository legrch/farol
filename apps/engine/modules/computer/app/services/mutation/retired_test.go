package mutation

import (
	"context"
	"errors"
	"testing"
)

type retiredRecords struct {
	settled bool
	err     error
}

func (r retiredRecords) Settled(context.Context) (bool, error) { return r.settled, r.err }

// What the records cannot say is never answered as settled.
func TestRetiredSettledIsWhatTheRecordsSay(t *testing.T) {
	for _, settled := range []bool{true, false} {
		got, err := Retired{Records: retiredRecords{settled: settled}}.Settled(context.Background(), SettledQuery{})
		if err != nil || got.Settled != settled {
			t.Fatal(settled, got, err)
		}
	}
	unreadable := errors.New("unreadable")
	got, err := Retired{Records: retiredRecords{settled: true, err: unreadable}}.Settled(context.Background(), SettledQuery{})
	if got != nil || !errors.Is(err, unreadable) {
		t.Fatal(got, err)
	}
}
