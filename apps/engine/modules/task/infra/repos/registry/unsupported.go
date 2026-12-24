//go:build !darwin && !linux

package registry

import "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"

func openFolder(string) (folder, error) { return nil, repo.ErrRegistryUnavailable }
