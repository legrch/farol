package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestAFailureKeepsItsClass(t *testing.T) {
	for kind, status := range map[failure.Kind]string{failure.Refused: "refused", failure.Unavailable: "unavailable", failure.Unknown: "unknown"} {
		got, err := refusal(failure.New(kind, "CODE"))
		if err != nil || got.Status != status || got.Code != "CODE" {
			t.Fatal(got, err)
		}
	}
	other := errors.New("x")
	if got, err := refusal(other); got != nil || err != other {
		t.Fatal(got, err)
	}
}
