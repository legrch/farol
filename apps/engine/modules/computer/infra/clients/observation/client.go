package observation

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
)

// Client opens the physical workspace named in the original admission.
type Client struct{}

var _ clientport.ObservationSource = Client{}

func New() Client {
	return Client{}
}

func (Client) Observe(seal process.Seal) (clientport.ObservationWorkspace, error) {
	return processclient.NewObservationWorkspace(clientport.ObservedWorkspace{
		WorkspaceID:  seal.WorkspaceID,
		Root:         seal.Root,
		RootIdentity: seal.RootIdentity,
	})
}
