//go:build !darwin && !linux

package fresh

import (
	"context"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestUnsupportedRefusesClaim(t *testing.T) {
	const want = "FRESH_SESSION_UNSUPPORTED"
	s, err := Acquire(context.Background(), profile.Root{}, "generation")
	if s != nil || err == nil || err.Error() != want {
		t.Fatal("claim admitted", err)
	}
	if err = s.Verify(); err == nil || err.Error() != want {
		t.Fatal("claim verified", err)
	}
	if err = s.Close(); err != nil || s.Root() != (profile.Root{}) {
		t.Fatal("absent claim has state", err)
	}
}
