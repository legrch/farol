package settled

import (
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// HoldsRestart applies only to a saved refusal of this exact target. A launcher
// that positively identified a no-process outcome may have kept its specific
// reason instead of the generic one recorded by startup. Neither permits Quit
// or the timer to launch the same update again.
func HoldsRestart(target release.Build, op release.Operation, action, code string) bool {
	return action == "apply" && op.Target == target && (code == NotStarted || updater.NoProcessReason(code))
}
