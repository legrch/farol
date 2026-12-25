package wait

import (
	"context"

	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// interrupted answers for the bare value whether it is one of the two context
// sentinels. Identity, never errors.Is: a value that only matches one is not it.
func interrupted(err error) bool {
	return err == context.Canceled || err == context.DeadlineExceeded
}

// join is nil without a non-nil cause, otherwise the updater's one outer
// failure (updaterdomain.Join).
func join(uncertain bool, causes ...error) error {
	return updaterdomain.Join(interrupted, uncertain, causes...)
}
