package policy

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestInspectRoutesByFilePolicy(t *testing.T) {
	ctx := context.Background()

	list := func(p authority.FilePolicy) clientport.ListRequest {
		return clientport.ListRequest{Workspace: clientport.Descriptor{FilePolicy: p}}
	}

	checkPolicy(t, "inspect", func(o *Client, p authority.FilePolicy) error {
		_, err := o.Inspect(ctx, list(p))
		return err
	})
}
