package start

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	custody "github.com/legrch/farol/modules/computer/app/services/custody"
)

// Keys is the key's owner as a start asks it.
type Keys struct{ Custody *custody.Service }

var _ capability.StartKeys = Keys{}

// Reference names the saved key to the tunnel client; stored is false where
// none is saved.
func (k Keys) Reference(ctx context.Context) (string, bool, error) {
	result, err := k.Custody.Reference(ctx, custody.ReferenceQuery{})
	if err != nil {
		return "", false, err
	}
	return result.Reference, result.Stored, nil
}
