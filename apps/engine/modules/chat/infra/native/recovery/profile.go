package recovery

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

// Profiles qualifies recovery profiles through pkg/profile, returning its
// errors unchanged.
type Profiles struct{}

var _ client.RecoveryProfiles = Profiles{}

// Valid applies profile.ValidBinding.
func (Profiles) Valid(p recovery.RecoveryProfile) bool {
	return profile.ValidBinding(profile.Binding(p))
}

// ValidPath applies profile.ValidPath.
func (Profiles) ValidPath(root string) bool { return profile.ValidPath(root) }

// Qualify applies profile.Qualify.
func (Profiles) Qualify(p recovery.RecoveryProfile) (client.QualifiedRecoveryProfile, error) {
	q, err := profile.Qualify(profile.Binding(p))
	if err != nil {
		return nil, err
	}
	return qualified{q}, nil
}

type qualified struct{ q *profile.Qualified }

func (q qualified) Roots() (recovery.RecoveryRoot, recovery.RecoveryRoot, error) {
	computer, chat, err := q.q.Roots()
	return recovery.RecoveryRoot(computer), recovery.RecoveryRoot(chat), err
}

func (q qualified) TaskRoot() (recovery.RecoveryRoot, error) {
	task, err := q.q.TaskRoot()
	return recovery.RecoveryRoot(task), err
}

func (q qualified) Close() error { return q.q.Close() }
