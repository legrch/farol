package registry

import "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"

// InspectOffline projects validated live-task bytes without opening a file.
// The caller is responsible for proving that an absent file is absent.
func InspectOffline(raw []byte) (bool, error) {
	if len(raw) > maxBytes {
		return false, repo.ErrRegistryCorrupt
	}
	state, err := decode(raw)
	if err != nil {
		return false, err
	}
	return state.Drained(), nil
}
