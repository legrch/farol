package folder

import (
	"context"
	"errors"
	"testing"
)

func TestOnlyAnInvalidRequestIsRefused(t *testing.T) {
	if out, err := refusal(errRequest); err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
		t.Fatal(out, err)
	}
	lost := errors.New("lost")
	if out, err := refusal(lost); out != nil || !errors.Is(err, lost) {
		t.Fatal(out, err)
	}
	if err := ended[struct{}](nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
