package authority

import (
	"errors"
	"testing"
)

func TestARootIsMeasuredByTheFoldersOwner(t *testing.T) {
	s, w := open(t)
	if result, err := s.Identify(t.Context(), "/work"); err != nil || result.Unread {
		t.Fatal(result, err)
	}
	w.fails = errPort
	if _, err := s.Identify(t.Context(), "/work"); !errors.Is(err, errPort) {
		t.Fatal(err)
	}
}
