package identity

import (
	"errors"
	"testing"
)

func TestNewIDAsksTheSourceForEachID(t *testing.T) {
	failure := errors.New("no entropy")
	calls := 0
	source := New(func() (string, error) {
		calls++
		if calls == 1 {
			return "chosen", nil
		}
		return "", failure
	})
	if value, err := source.NewID(); value != "chosen" || err != nil {
		t.Fatal(value, err)
	}
	if value, err := source.NewID(); value != "" || err != failure {
		t.Fatal(value, err)
	}
}
