package process

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Observer opens the physical workspace named in the original admission.
type Observer struct{}

func NewObserver() Observer {
	return Observer{}
}

func (Observer) Observe(seal process.Seal) (clientport.ObservationWorkspace, error) {
	return NewObservationWorkspace(clientport.ObservedWorkspace{
		WorkspaceID:  seal.WorkspaceID,
		Root:         seal.Root,
		RootIdentity: seal.RootIdentity,
	})
}
