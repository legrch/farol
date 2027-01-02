//go:build !darwin && !linux

package boundary

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func TestNativeBoundaryIsUnavailableOffDarwinAndLinux(t *testing.T) {
	b := NativeBoundary()
	if err := b.Verify(context.Background(), selectionclient.Selection{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("verify", err)
	}
	if p, err := b.Launch(context.Background(), selectionclient.Selection{}); p != nil || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("launch", err)
	}
	if server := ServerOf("/"); server != (codex.ServerIdentity{}) {
		t.Fatal("measured", server)
	}
}
