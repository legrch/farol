package policy

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Change reads one command of the closed set as a change of the settings
// owner's own document: the same rules over the same facts, applied there
// instead of in the desktop.
func Change(raw []byte) (settings.Change, error) {
	var command change
	if strict(raw, &command) != nil {
		return nil, errInput
	}
	return func(before *document.Object) (*document.Object, error) {
		var read facts
		if strict(document.Compact(settings.Facts(before)), &read) != nil {
			return nil, errInput
		}
		answer, err := run(read, command)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(answer)
		if err != nil {
			return nil, err
		}
		value, err := document.Decode(encoded)
		if err != nil {
			return nil, err
		}
		patch, _ := value.(*document.Object)
		return settings.Patched(before, patch)
	}, nil
}
