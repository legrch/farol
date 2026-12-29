package observation

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
)

type writer struct {
	got settings.SaveObservationCommand
}

func (w *writer) SaveObservation(_ context.Context, cmd settings.SaveObservationCommand) (*settings.SaveObservationResult, error) {
	w.got = cmd
	return &settings.SaveObservationResult{}, nil
}

func TestSave(t *testing.T) {
	w := &writer{}
	in := Request{State: "completed", Code: "CODE", Partition: "page", Updated: time.Unix(1, 0)}
	answer, err := New(w).Save(context.Background(), in)
	if err != nil || answer == nil || w.got != (settings.SaveObservationCommand{State: in.State, Code: in.Code, Partition: in.Partition, Updated: in.Updated}) {
		t.Fatal(answer, err, w.got)
	}
}
