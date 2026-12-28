package delivery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
)

func TestACallThatEndedBeforeItsMethodIsCancelled(t *testing.T) {
	if err := ended(new(int)); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestARefusalHasItsCodeAndAnyOtherErrorStays(t *testing.T) {
	for want, err := range map[string]error{
		"invalid_ingress_request": errRequest, "update_delivery_busy": work.ErrBusy,
		"update_delivery_unavailable": work.ErrUnavailable, "update_delivery_other_work": work.ErrOtherWork,
	} {
		if out, failed := refusal(err); failed != nil || out.Status != "refused" || out.Code != want || out.Data != nil {
			t.Error(want, out, failed)
		}
	}
	lost := errors.New("lost")
	if out, err := refusal(lost); out != nil || !errors.Is(err, lost) {
		t.Error(out, err)
	}
}
