//go:build !darwin

package recovery

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/profile"
)

func TestPreservationIsRefusedOffDarwin(t *testing.T) {
	if err := Verify(context.Background(), profile.Binding{}, profile.Root{}, profile.Root{}, &Preservation{}); err != handoff.Refused {
		t.Fatal(err)
	}
	if err := RefusePending(profile.Binding{}); err != handoff.Refused {
		t.Fatal(err)
	}
}
