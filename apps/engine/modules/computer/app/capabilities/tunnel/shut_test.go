package tunnel

import (
	"testing"
)

func TestTheOwnerIsShutOnceItWasShutDown(t *testing.T) {
	s := serve(t)
	if s.Shut() {
		t.Fatal("shut before")
	}
	if err := s.Shutdown(func() {}); err != nil || !s.Shut() {
		t.Fatal(err)
	}
}
