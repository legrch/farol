package registry

import (
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/host"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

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
	// An offline reader has no browser to pre-validate the stored address.
	// Keep the legacy store's decoding and restoration behavior unchanged.
	for _, task := range state.Tasks {
		address := strings.TrimLeftFunc(task.ConversationURL, func(r rune) bool { return r <= ' ' })
		if address != "" && !host.Parses(address) {
			return false, repo.ErrRegistryCorrupt
		}
	}
	return state.Drained(), nil
}
