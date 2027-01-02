package observation

import (
	"context"
	"testing"
	"time"
)

type observed struct {
	State     string
	Code      string
	Partition string
	Updated   time.Time
}

type writer struct {
	got observed
}

func (w *writer) SaveObservation(_ context.Context, state, code, partition string, updated time.Time) error {
	w.got = observed{state, code, partition, updated}
	return nil
}

func TestSave(t *testing.T) {
	w := &writer{}
	in := Request{
		State:     "completed",
		Code:      "CODE",
		Partition: "page",
		Updated:   time.Unix(1, 0),
	}
	answer, err := New(w).Save(context.Background(), in)
	if err != nil || answer == nil || w.got != (observed{
		State:     in.State,
		Code:      in.Code,
		Partition: in.Partition,
		Updated:   in.Updated,
	}) {
		t.Fatal(answer, err, w.got)
	}
}
