package start

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	custody "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
)

// Keys is the key's owner as a start and the tunnel's configuration ask it.
// Without one, which is a launch with no state directory, no key is named.
type Keys struct{ Custody *custody.Service }

var errKeys = errors.New("CONNECTOR_CREDENTIAL_STORE_FAILED")

var _ capability.StartKeys = Keys{}

// Reference names the saved key to the tunnel client; stored is false where
// none is saved.
func (k Keys) Reference(ctx context.Context) (string, bool, error) {
	if k.Custody == nil {
		return "", false, errKeys
	}
	result, err := k.Custody.Reference(ctx, custody.ReferenceQuery{})
	if err != nil {
		return "", false, err
	}
	return result.Reference, result.Stored, nil
}
