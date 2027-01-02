package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type ReadRouteSelectParams struct {
	Expected authority.Binding
	Kind     authority.Capability
}

// ReadRoute supplies the file client and one operation's access to the current owners.
type ReadRoute interface {
	Select(context.Context, ReadRouteSelectParams) (ExecutionAccessRepository, error)
	SelectCatalogue(context.Context, authority.Binding) (ExecutionAccessRepository, error)
	Native() clientport.Workspace
}
