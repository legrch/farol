package invocation

import (
	"errors"
	"fmt"
	"testing"
)

func TestOnlyARequestOfTheCommandsIsRefused(t *testing.T) {
	for _, err := range []error{ErrRequest, fmt.Errorf("body: %w", ErrRequest), errors.Join(errors.New("lost"), ErrRequest)} {
		if out, failed := Refused(err); failed != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || out.Data != nil {
			t.Error(err, out, failed)
		}
	}
	for _, err := range []error{errors.New("lost"), errors.New(ErrRequest.Error()), ErrBody, nil} {
		if out, failed := Refused(err); out != nil || failed != err {
			t.Error(err, out, failed)
		}
	}
}
