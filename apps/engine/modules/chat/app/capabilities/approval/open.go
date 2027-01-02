package approval

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Owners opens one Capability per conversation behind the account owner port. Gate
// supplies the dedicated serialization of each one.
type Owners struct {
	Gate func() owner.Gate
}

func (o Owners) Open(params capabilityport.OpenParams) (capabilityport.AccountOwner, error) {
	s, err := New(params.Scope, o.Gate(), params.Clock)
	if err != nil {
		return nil, err
	}
	return s, nil
}
