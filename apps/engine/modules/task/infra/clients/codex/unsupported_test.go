//go:build !darwin && !linux

package codex

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestNativeBoundaryIsUnavailableOffDarwinAndLinux(t *testing.T) {
	b := NativeBoundary()
	if err := b.Verify(context.Background(), Selection{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("verify", err)
	}
	if p, err := b.Launch(context.Background(), Selection{}); p != nil || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("launch", err)
	}
	if _, err := NewConnections("").Attach(context.Background(), clientport.CodexHost{}); err == nil {
		t.Fatal("attached")
	}
	if server := ServerOf("/"); server != (codex.ServerIdentity{}) {
		t.Fatal("measured", server)
	}
}
