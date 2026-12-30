package approval

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Owners opens one Service per conversation behind the account owner port. Gate
// supplies the dedicated serialization of each one.
type Owners struct{ Gate func() domainowner.Gate }

func (o Owners) Open(scope account.Scope, clock client.AccountClock) (client.AccountOwner, error) {
	s, err := New(scope, o.Gate(), clock)
	if err != nil {
		return nil, err
	}
	return For(s), nil
}

// Owner issues grants and withdraws them under the same service gate.
type Owner struct{ *Service }

// For binds the grant issuer to the existing revocable owner.
func For(s *Service) Owner { return Owner{s} }
