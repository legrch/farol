package continuity

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Without its kept original nothing is known of a summary, and an original that
// cannot be read decides nothing.
func TestASummaryIsKnownByItsKeptOriginal(t *testing.T) {
	store, e := newMemory(), newEngine()
	port := adapter{ContinuityDependencies{Store: store, Engine: e}}
	ask := session.SummaryAsk{Binding: binding, Request: request}
	key := binding.TaskID + "/" + request.OperationID
	original := session.Original{OperationID: request.OperationID, Binding: binding, Source: request.Source, SourceBoundary: "other"}
	for range 2 {
		if _, known, err := port.Known(bg, ask); known || err != nil || len(e.effects) != 0 {
			t.Error(known, err, e.effects)
		}
		store.originals[key] = original
	}
	store.fail = "source"
	if _, known, err := port.Known(bg, ask); known || !errors.Is(err, client.ErrSummaryUnread) || len(e.effects) != 0 {
		t.Error(known, err, e.effects)
	}
	store.fail, original.SourceBoundary = "", request.SourceBoundary
	store.originals[key] = original
	if _, _, err := port.Known(bg, ask); err != nil || len(e.effects) != 1 {
		t.Error(err, e.effects)
	}
}
