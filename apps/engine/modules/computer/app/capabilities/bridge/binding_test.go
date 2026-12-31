package bridge

import (
	"sync"
	"testing"

	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// A session is named while it is held, and the name handed out is a copy.
func TestTheBindingIsTheOpenSessions(t *testing.T) {
	held := connectorwire.Binding{RuntimeID: "runtime"}
	s := New(Dependencies{State: &sync.Mutex{}})
	if binding, open := s.Binding(); open || binding != (connectorwire.Binding{}) {
		t.Fatal(binding, open)
	}
	s.current = &held
	binding, open := s.Binding()
	if !open || binding != held {
		t.Fatal(binding, open)
	}
	binding.RuntimeID = "changed"
	if s.current.RuntimeID != "runtime" {
		t.Fatal("the held name was handed out")
	}
}
