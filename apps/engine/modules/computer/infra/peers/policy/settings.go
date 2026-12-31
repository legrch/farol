// Package policy asks Task, in process and over its published contracts, what a
// saved settings document means to it.
package policy

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
)

var errSettingsUnavailable = errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")

// Comparison is Task's published comparison of two documents' facts.
type Comparison interface {
	Compare(context.Context, settingsapi.Request) (*settingsapi.Response, error)
}

// Tasks compares what two documents give running Tasks.
type Tasks struct{ Settings Comparison }

var _ peer.DocumentTasks = Tasks{}

// Changed reports that the second document gives running Tasks something else.
func (t Tasks) Changed(ctx context.Context, before, after *document.Object) (bool, error) {
	return t.compared(ctx, document.Compact(settings.TaskFacts(before)), document.Compact(settings.TaskFacts(after)))
}

// compared asks over the facts. A failure of the owner is an error, never
// equality.
func (t Tasks) compared(ctx context.Context, before, candidate []byte) (bool, error) {
	result, err := t.Settings.Compare(ctx, settingsapi.Request{Before: before, Candidate: candidate})
	if err != nil || result == nil {
		return false, errSettingsUnavailable
	}
	return result.Changed, nil
}
