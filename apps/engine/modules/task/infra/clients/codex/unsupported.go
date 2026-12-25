//go:build !darwin && !linux

package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type unavailableBoundary struct{}

func NativeBoundary() Boundary                                      { return unavailableBoundary{} }
func nativeBoundaries() (func() Boundary, func() int)               { return NativeBoundary, func() int { return 0 } }
func (unavailableBoundary) Verify(context.Context, Selection) error { return task.ErrUnavailable }
func (unavailableBoundary) Launch(context.Context, Selection) (Process, error) {
	return nil, task.ErrUnavailable
}

// Revisions reads nothing where the Git metadata reader does not exist.
type Revisions struct{}

func (Revisions) Head(context.Context, task.Root) (string, error) { return "", task.ErrUnavailable }
