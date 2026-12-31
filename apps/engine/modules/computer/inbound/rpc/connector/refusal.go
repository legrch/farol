package connector

import (
	"errors"

	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and the session is not asked for.
var errRequest = errors.New("invalid request of the connector's session")

func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	return envelope.Result(nil, err)
}

// observationRefusal keeps the classified refusal of the workspace instead of
// making it a lost result.
func observationRefusal(err error) (*envelope.Outcome, error) {
	// Checked first: a classified cause must not make this call's own renewal known.
	// A root that was unknown before refused the call before it wrote anything.
	var uncertain *publicationsvc.Uncertain
	if errors.As(err, &uncertain) && uncertain.Claimed {
		return nil, err
	}
	var workspace *workspacedomain.Failure
	if errors.As(err, &workspace) {
		return &envelope.Outcome{Status: "refused", Code: workspace.Code}, nil
	}
	return refusal(err)
}

// ended answers a call that ended before the session was asked as the session
// answers one that ended before it had its turn: nothing was done.
func ended[Body any](*Body) error { return workspacedomain.Unavailable() }
