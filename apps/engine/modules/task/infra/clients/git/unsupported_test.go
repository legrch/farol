//go:build !darwin && !linux

package git

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestClientRefusesUnsupportedSystems(t *testing.T) {
	if id, err := (Client{}).Head(context.Background(), task.Root{}); id != "" || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("revision", id, err)
	}
	if _, err := (Client{}).Measure("/"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("folder", err)
	}
	if err := (Client{}).Shares(context.Background(), task.Root{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("shares", err)
	}
	if _, err := (Client{}).Repository(context.Background(), "/"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("repository", err)
	}
}
