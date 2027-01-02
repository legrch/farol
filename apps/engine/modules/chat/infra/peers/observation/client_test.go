package observation

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	observationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/observation"
)

type writer struct {
	got observationpeer.Request
}

func (w *writer) Save(_ context.Context, in observationpeer.Request) (*observationpeer.Response, error) {
	w.got = in
	return nil, nil
}

func TestMissingAnswerIsUnknown(t *testing.T) {
	w := &writer{}
	seen := peerport.Observation{
		State:     "outcome_unknown",
		Code:      "CODE",
		Partition: "page",
		Updated:   time.Unix(1, 0),
	}
	err := (&Client{computer: w}).Save(context.Background(), seen)
	if err == nil || failure.Of(err) != failure.Unknown || w.got != (observationpeer.Request{
		State:     seen.State,
		Code:      seen.Code,
		Partition: seen.Partition,
		Updated:   seen.Updated,
	}) {
		t.Fatal(w.got, err)
	}
}
