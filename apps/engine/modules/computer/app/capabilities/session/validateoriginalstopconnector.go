package session

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// NoOriginalStop validates no original Stop: the port of a slot that no original
// Stop closes.
type NoOriginalStop struct{}

// ValidateOriginalStopConnector refuses every connector.
func (NoOriginalStop) ValidateOriginalStopConnector(context.Context, repoport.ValidateOriginalStopConnectorParams) error {
	return workspace.Unavailable()
}
