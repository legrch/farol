//go:build unix

package tunnel

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/argument"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
)

func TestDoctorChecksTheProfile(t *testing.T) {
	h := newHarness(t, "ready")
	doctor := clientport.TunnelDoctor{Executable: h.start.Executable}
	must(t, h.supervisor.Doctor(context.Background(), doctor))
	if got := h.arguments(); !slices.Equal(got, argument.DoctorArguments(place.ProfileRoot(h.root))) {
		t.Fatalf("arguments %q", got)
	}
	h.write("command", "fail")
	err := h.supervisor.Doctor(context.Background(), doctor)
	if !errors.Is(err, errDoctorFailed) || failure.Of(err) != failure.Failed || h.supervisor.State().Unresolved {
		t.Fatalf("doctor: %v", err)
	}
}
