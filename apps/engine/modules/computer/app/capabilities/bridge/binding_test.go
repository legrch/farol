package bridge

import (
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// A session is named while it is held, and the name handed out is a copy.
func TestTheBindingIsTheOpenSessions(t *testing.T) {
	held := identity.Binding{RuntimeID: "runtime"}
	s := New(Deps{State: &sync.Mutex{}})
	if binding := s.Binding(); binding != nil {
		t.Fatal(binding)
	}
	s.current = &held
	binding := s.Binding()
	if binding == nil || *binding != held {
		t.Fatal(binding)
	}
	binding.RuntimeID = "changed"
	if s.current.RuntimeID != "runtime" {
		t.Fatal("the held name was handed out")
	}
}
