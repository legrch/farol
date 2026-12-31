// Package settings asks Task to compare what two documents give it.
package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
)

var errSettingsUnavailable = errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")

// comparison is Task's published comparison of two documents' facts.
type comparison interface {
	Compare(context.Context, settingsapi.Request) (*settingsapi.Response, error)
}

// Client compares what two documents give running Tasks.
type Client struct{ owner comparison }

var _ peer.DocumentTasks = Client{}

// New makes a client of owner.
func New(owner comparison) Client {
	return Client{owner: owner}
}

// Changed reports that the second document gives running Tasks something else.
func (t Client) Changed(ctx context.Context, before, after *document.Object) (bool, error) {
	return t.compared(ctx, document.Compact(settings.TaskFacts(before)), document.Compact(settings.TaskFacts(after)))
}

// compared asks over the facts. A failure of the owner is an error, never
// equality.
func (t Client) compared(ctx context.Context, before, candidate []byte) (bool, error) {
	result, err := t.owner.Compare(ctx, settingsapi.Request{Before: before, Candidate: candidate})
	if err != nil || result == nil {
		return false, errSettingsUnavailable
	}
	return result.Changed, nil
}
