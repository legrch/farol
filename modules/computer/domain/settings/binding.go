package settings

import (
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
)

// Separately reports that a second app check may be asked over this document
// beside the pending one: the connector rules hold, and no edit and no other
// setup step is unsettled.
func Separately(d *document.Object, scope connector.SeparateScope, buildID string) bool {
	held, err := record(d)
	if err != nil || d.At("computer.pendingEdit") != nil {
		return false
	}
	for _, step := range []string{"computer", "chatgpt", "hosts", "verify"} {
		if d.Flag("setup." + step + ".outcomeUnknown") {
			return false
		}
	}
	return scope.Current(held, buildID)
}
