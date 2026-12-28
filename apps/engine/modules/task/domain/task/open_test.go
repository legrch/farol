package task

import (
	"errors"
	"testing"
)

type refusing bool

func (r refusing) Error() string { return "refusing" }
func (r refusing) Refused() bool { return bool(r) }

func TestOnlyAPlainRefusalOfAnOpeningProvesThatNothingIsLeft(t *testing.T) {
	for name, c := range map[string]struct {
		err      error
		unproved bool
	}{
		"opened":           {nil, false},
		"unavailable":      {ErrUnavailable, false},
		"refused":          {refusing(true), false},
		"not refused":      {refusing(false), true},
		"joined":           {errors.Join(refusing(true), ErrUnknown), true},
		"joined and plain": {errors.Join(ErrUnavailable), true},
		"foreign":          {ErrState, true},
	} {
		if got := Unproved(c.err); got != c.unproved {
			t.Error(name, got)
		}
	}
}
