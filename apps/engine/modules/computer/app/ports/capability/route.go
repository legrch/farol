package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ReadRoute supplies the file client and one operation's access to the current owners.
type ReadRoute interface {
	Select(context.Context, authority.Binding, authority.Capability) (ExecutionAccessRepository, error)
	SelectCatalogue(context.Context, authority.Binding) (ExecutionAccessRepository, error)
	Native() clientport.Workspace
}
