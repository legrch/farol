// Package settings adapts the Task owner to the writer of the settings
// document: the comparison of what two documents say to Task, and the identity
// of their model policy. It owns no writer, provider or admission.
package settings

import (
	"context"
	"errors"

	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/settings"
)

var errSettingsUnavailable = errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")

// Compared answers the comparison in process, to the owner that writes the
// settings the facts come from. An owner failure is an error, never equality.
func Compared(settings *contract.Contract) func(context.Context, []byte, []byte) (bool, error) {
	return func(ctx context.Context, before, candidate []byte) (bool, error) {
		result, err := settings.Compare(ctx, contract.Request{Before: before, Candidate: candidate})
		if err != nil || result == nil {
			return false, errSettingsUnavailable
		}
		return result.Changed, nil
	}
}
