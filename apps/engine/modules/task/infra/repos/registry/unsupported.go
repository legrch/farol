//go:build !darwin && !linux

package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func (*owned) Sweep(context.Context, registry.Stored) error { return repo.ErrRegistryUnavailable }

func openFolder(string) (folder, error) { return nil, repo.ErrRegistryUnavailable }
