package task

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Unproved says that an opening may have left something open or half written:
// only a plain refusal of the opening says that it did not.
func Unproved(err error) bool {
	if err == nil || err == domain.ErrUnavailable {
		return false
	}
	// A composition failure says itself whether it is one. A joined or a
	// foreign error says nothing.
	refusal, says := err.(interface {
		Refused() bool
	})
	return !says || !refusal.Refused()
}
