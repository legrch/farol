package bridge

import (
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// The open session comes before the last closed one, which keeps why it ended.
func TestTheLastSessionIsTheOpenOrTheClosedOne(t *testing.T) {
	open, closed := connectorwire.Binding{RuntimeID: "open"}, connectorwire.Binding{RuntimeID: "closed"}
	s := New(Dependencies{State: &sync.Mutex{}})
	if last := s.Last(); last != (connector.Session{}) {
		t.Fatal(last)
	}
	s.closure, s.ended = &connector.CloseReceipt{Binding: closed}, connector.EndedByLoss
	if last := s.Last(); last != (connector.Session{Binding: closed, Ended: connector.EndedByLoss}) {
		t.Fatal(last)
	}
	s.current = &open
	if last := s.Last(); last != (connector.Session{Binding: open, Open: true}) {
		t.Fatal(last)
	}
}
