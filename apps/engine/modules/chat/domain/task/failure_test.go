package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestEveryReasonWroteNothing(t *testing.T) {
	for _, why := range []*failure.Error{
		ErrSettings, ErrReview, ErrAccount, ErrWorkspace, ErrUnidentified, ErrReadPending, ErrAttachmentPending,
		ErrReadAbsent, ErrAttachmentAbsent, ErrReadExpired, ErrAttachmentExpired,
		ErrType, ErrSize, ErrMissing, ErrSelection, ErrStaging,
	} {
		if why.Kind() != failure.Refused {
			t.Error(why.Code())
		}
	}
}
