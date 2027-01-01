//go:build !darwin && !linux

package git

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (Client) Head(context.Context, task.Root) (string, error) {
	return "", domain.ErrUnavailable
}

func (Client) Measure(string) (task.Root, error) {
	return task.Root{}, domain.ErrUnavailable
}

func (Client) Shares(context.Context, task.Root) error {
	return domain.ErrUnavailable
}

func (Client) Repository(context.Context, string) (task.Root, error) {
	return task.Root{}, domain.ErrUnavailable
}
