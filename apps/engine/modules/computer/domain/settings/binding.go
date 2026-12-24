package settings

import (
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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

// MarkPending marks an app check as pending only over the document its Send was
// claimed for: the writer asks in its own turn, since another write may have
// landed while the claim was made. A separate check has its own conditions; any
// other one stands beside no unsettled outcome.
func MarkPending(scope connector.AppScope, separate *connector.SeparateScope) Change {
	mark := Recorded(func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordPending(s, scope.RuntimeGeneration)
	})
	return func(before *document.Object) (*document.Object, error) {
		held, err := record(before)
		if err != nil {
			return nil, err
		}
		claimed := scope.Claimable(held)
		if separate == nil {
			claimed = claimed && !held.Connect.OutcomeUnknown
		} else {
			claimed = claimed && Separately(before, *separate, scope.BuildID)
		}
		if !claimed {
			return nil, connector.RefusedInput
		}
		return mark(before)
	}
}
