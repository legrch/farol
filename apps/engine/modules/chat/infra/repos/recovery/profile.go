package recovery

import (
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

// Profiles qualifies recovery profiles through pkg/profile, returning its
// errors unchanged.
type Profiles struct{}

var _ clientport.RecoveryProfiles = Profiles{}

// Qualify applies profile.Qualify.
func (Profiles) Qualify(p recovery.RecoveryProfile) (clientport.QualifiedRecoveryProfile, error) {
	q, err := profile.Qualify(profile.Binding(p))
	if err != nil {
		return nil, err
	}
	return qualified{q}, nil
}

type qualified struct {
	q *profile.Qualified
}

func (q qualified) Roots() (*clientport.RootsResult, error) {
	computer, chat, err := q.q.Roots()
	if err != nil {
		return nil, err
	}
	return &clientport.RootsResult{
		Computer: recovery.RecoveryRoot(computer),
		Chat:     recovery.RecoveryRoot(chat),
	}, nil
}

func (q qualified) Close() error {
	return q.q.Close()
}
