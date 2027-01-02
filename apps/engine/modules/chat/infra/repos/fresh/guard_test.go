//go:build darwin || linux

package fresh

import (
	"errors"
	"testing"
)

func TestGuardOfAStartWithoutASessionNeverConfirms(t *testing.T) {
	if err := Guard(nil).Verify(); !errors.Is(err, errClaimUnconfirmed) {
		t.Fatal("an absent claim confirmed", err)
	}
	held := &Repo{}
	if Guard(held) != held {
		t.Fatal("the held claim is not the guard")
	}
}
