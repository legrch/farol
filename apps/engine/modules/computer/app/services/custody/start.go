package custody

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Keys is the key's owner as a start and the tunnel's configuration ask it.
// Without one, which is a launch with no state directory, no key is named.
type Keys struct{ Custody *Service }

var errKeys = errors.New(codeStore)

var _ capability.StartKeys = Keys{}

// Reference names the saved key to the tunnel client; stored is false where
// none is saved.
func (k Keys) Reference(ctx context.Context) (string, bool, error) {
	if k.Custody == nil {
		return "", false, errKeys
	}
	result, err := k.Custody.Reference(ctx, ReferenceQuery{})
	if err != nil {
		return "", false, err
	}
	return result.Reference, result.Stored, nil
}
