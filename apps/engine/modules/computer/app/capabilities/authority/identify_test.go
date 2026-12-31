package authority

import (
	"errors"
	"testing"
)

func TestARootIsMeasuredByTheFoldersOwner(t *testing.T) {
	s, w := open(t)
	if _, unread, err := s.Identify(t.Context(), "/work"); unread || err != nil {
		t.Fatal(unread, err)
	}
	w.fails = errPort
	if _, _, err := s.Identify(t.Context(), "/work"); !errors.Is(err, errPort) {
		t.Fatal(err)
	}
}
