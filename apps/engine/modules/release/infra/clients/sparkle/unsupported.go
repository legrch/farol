//go:build !darwin || !cgo

package sparkle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func New(_ string) *client {
	return &client{}
}

func (c *client) Loop(run func() int) int {
	return run()
}

func (c *client) Check(context.Context, func(update.Release) bool) (bool, error) {
	return false, nil
}

func (c *client) Install(context.Context, bool) error {
	return nil
}

func (c *client) Discard() {}
