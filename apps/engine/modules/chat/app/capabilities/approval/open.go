package approval

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Owners opens one Capability per conversation behind the account owner port. Gate
// supplies the dedicated serialization of each one.
type Owners struct {
	Gate func() owner.Gate
}

func (o Owners) Open(scope account.Scope, clock clientport.AccountClock) (capabilityport.AccountOwner, error) {
	s, err := New(scope, o.Gate(), clock)
	if err != nil {
		return nil, err
	}
	return s, nil
}
