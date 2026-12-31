package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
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
		"unavailable":      {domain.ErrUnavailable, false},
		"refused":          {refusing(true), false},
		"not refused":      {refusing(false), true},
		"joined":           {errors.Join(refusing(true), domain.ErrUnknown), true},
		"joined and plain": {errors.Join(domain.ErrUnavailable), true},
		"foreign":          {domain.ErrState, true},
	} {
		if got := Unproved(c.err); got != c.unproved {
			t.Error(name, got)
		}
	}
}
