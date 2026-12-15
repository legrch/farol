package continuity

import (
	"errors"
	"testing"
)

func TestNewRefusesANilCustody(t *testing.T) {
	if s, err := New(nil); s != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("%v %v", s, err)
	}
}
