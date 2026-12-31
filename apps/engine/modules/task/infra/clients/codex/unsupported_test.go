//go:build !darwin && !linux

package codex

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestNativeBoundaryIsUnavailableOffDarwinAndLinux(t *testing.T) {
	b := NativeBoundary()
	if err := b.Verify(context.Background(), Selection{}); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("verify", err)
	}
	if p, err := b.Launch(context.Background(), Selection{}); p != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("launch", err)
	}
	if id, err := (Revisions{}).Head(context.Background(), task.Root{}); id != "" || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("revision", id, err)
	}
	if _, err := (Folders{}).Measure("/"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("folder", err)
	}
	if _, err := NewConnections("").Attach(context.Background(), client.CodexHost{}); err == nil {
		t.Fatal("attached")
	}
	if server := ServerOf("/"); server != (domain.ServerIdentity{}) {
		t.Fatal("measured", server)
	}
}
