package conversation

import (
	"context"
	"errors"
	"testing"
)

type observation struct {
	err     error
	changed chan struct{}
}

func (o observation) Observe(context.Context) (bool, <-chan struct{}, error) {
	return true, o.changed, o.err
}

func TestObservePublishesOnlyAnAnsweredFact(t *testing.T) {
	changed := make(chan struct{})
	for _, err := range []error{nil, errors.New("unavailable")} {
		got, cause := New(observation{err, changed}).Observe(context.Background(), ObserveRequest{})
		if cause != err || err != nil && got != nil || err == nil && (got == nil || !got.OutcomeUnknown || got.Changed != changed) {
			t.Fatal(got, cause)
		}
	}
}
