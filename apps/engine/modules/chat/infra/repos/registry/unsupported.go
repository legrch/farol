//go:build !darwin && !linux

package registry

import repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"

func openFolder(string) (folder, error) {
	return nil, repoport.ErrRegistryUnavailable
}
