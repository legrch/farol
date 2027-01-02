//go:build !darwin && !linux

package boundary

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

type unavailableBoundary struct{}

// ServerOf measures no server here.
func ServerOf(string) codex.ServerIdentity {
	return codex.ServerIdentity{}
}

func NativeBoundary() Boundary {
	return unavailableBoundary{}
}

func NativeBoundaries() (func() Boundary, func() int) {
	return NativeBoundary, func() int { return 0 }
}

func (unavailableBoundary) Verify(context.Context, selectionclient.Selection) error {
	return domain.ErrUnavailable
}

func (unavailableBoundary) Launch(context.Context, selectionclient.Selection) (Process, error) {
	return nil, domain.ErrUnavailable
}
