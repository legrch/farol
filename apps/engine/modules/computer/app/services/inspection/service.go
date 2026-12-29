// Package inspection runs the closed Computer store inspections that trusted
// recovery composition joins with its own claims. It adds no policy: each
// operation delegates once to its port, keeps the visitor synchronous and
// returns the store's error unchanged. Lock order across operations belongs to
// the caller, which nests a mutation inspection inside an access visitor.
package inspection

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// ErrUnavailable reports a missing service or an absent inspection result.
var ErrUnavailable = errors.New("computer inspection unavailable")

// Service holds both stores: recovery nests a mutation visit inside an access visit.
type Service struct {
	access   repo.ClosedAccessInspector
	mutation repo.ClosedMutationInspector
}

// New needs both stores. Without one of them the role is absent, and an absent
// role answers ErrUnavailable to every query.
func New(access repo.ClosedAccessInspector, mutation repo.ClosedMutationInspector) *Service {
	if access == nil || mutation == nil {
		return nil
	}
	return &Service{access: access, mutation: mutation}
}

// available: the peer calls a nil service for an absent role.
func (s *Service) available() bool {
	return s != nil && s.access != nil && s.mutation != nil
}
