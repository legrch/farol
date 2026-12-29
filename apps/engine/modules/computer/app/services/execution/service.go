// Package execution reissues time under the existing Computer authority owner.
// Each returned lease belongs to one operation; this service stores no mutable
// current execution, Task/Turn lifecycle, journal, executor or retry state.
package execution

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Ceiling comes from trusted existing admission/launch composition, never a
// request. Reissue requires both this sealed policy and independently current
// task and Computer owners. A restart must restore the original admitted seal.
type Ceiling struct {
	Participant authority.Participant
	Approval    authority.Approval
}

type Service struct {
	access  repo.AccessRepository
	tasks   peer.CurrentTaskAdmission
	clock   port.Clock
	ceiling Ceiling
}

func New(access repo.AccessRepository, tasks peer.CurrentTaskAdmission, clock port.Clock, ceiling Ceiling) (*Service, error) {
	if access == nil || tasks == nil || clock == nil {
		return nil, unavailable()
	}
	ceiling.Participant = ceiling.Participant.Clone()
	ceiling.Approval = ceiling.Approval.Clone()
	return &Service{access: access, tasks: tasks, clock: clock, ceiling: ceiling}, nil
}
