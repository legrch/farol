package connection

import (
	"context"
	"errors"
	"testing"
)

func TestOnlyARequestOfTheCommandsIsRefused(t *testing.T) {
	out, err := refusal(errRequest)
	if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
		t.Fatal(out, err)
	}
	lost := errors.New("lost")
	if out, err := refusal(lost); out != nil || !errors.Is(err, lost) {
		t.Fatal(out, err)
	}
	if err := ended(new(struct{})); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
