package capability

import "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"

// ModelResolver maps the configured policy and one request to a detached
// capture for the confirmed account.
type ModelResolver interface {
	Resolve(ResolveParams) (*selection.Capture, error)
}

type ResolveParams struct {
	Policy    selection.TaskPolicy
	Requested selection.ModelRequest
	Profiles  []selection.BrowserProfile
	AccountID string
}
