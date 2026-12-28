package host

import (
	"context"
	"errors"
	"testing"
)

func TestOnlyARequestTheOwnerRefusesIsInvalid(t *testing.T) {
	out, err := refusal(errRequest)
	if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
		t.Fatalf("%+v %v", out, err)
	}
	failure := errors.New("the owner failed")
	if out, err := refusal(failure); out != nil || err != failure {
		t.Fatalf("%+v %v", out, err)
	}
	if !errors.Is(ended(&struct{}{}), context.Canceled) {
		t.Fatal("not a cancelled call")
	}
}
