package settings

import (
	"context"
	"errors"
	"testing"
)

func TestOnlyTheRefusalsOfThisServerAreClassified(t *testing.T) {
	for err, want := range map[error][2]string{
		errRequest:   {"refused", "invalid_ingress_request"},
		errQuiet:     {"unavailable", "settings_document_quiet"},
		errUnsettled: {"unavailable", "settings_document_unsettled"},
	} {
		if out, failed := refusal(err); failed != nil || out.Status != want[0] || out.Code != want[1] {
			t.Error(err, out, failed)
		}
	}
	lost := errors.New("lost")
	if out, err := refusal(lost); out != nil || !errors.Is(err, lost) {
		t.Fatal(out, err)
	}
	if err := ended(new(struct{})); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
