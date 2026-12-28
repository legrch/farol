package browser

import (
	"errors"
	"testing"
)

func TestARefusalHasItsStatusAndCode(t *testing.T) {
	for err, want := range map[error][2]string{
		errRequest:     {"refused", "invalid_ingress_request"},
		errUnavailable: {"unavailable", "browser_exchange_unavailable"},
		errRefused:     {"refused", "browser_reply_refused"},
	} {
		if out, failed := refusal(err); failed != nil || out.Status != want[0] || out.Code != want[1] {
			t.Error(err, out, failed)
		}
	}
	lost := errors.New("lost")
	if out, err := refusal(lost); out != nil || err != lost {
		t.Error("an unclassified error became known", out, err)
	}
}
