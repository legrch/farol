package capability

import "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"

// ModelResolver maps the configured policy and one request to a detached
// capture for the confirmed account.
type ModelResolver interface {
	Resolve(policy selection.TaskPolicy, requested selection.ModelRequest, profiles []selection.BrowserProfile, accountID string) (*selection.Capture, error)
}
