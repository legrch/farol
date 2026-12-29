package lifecycle

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// patience is how long a preparation or a proof waits for the members to go.
const patience = 5 * time.Second

type Service struct {
	files   repo.Lifecycle
	history capability.ShellHistory
	id      string

	// turn guards what follows: one value in it is the right to use it.
	turn        chan struct{}
	state       domain.State
	interrupted bool
	// stopped is closed by the next Stop of this owner and replaced.
	stopped chan struct{}
}

// New names this owner's lifetime, so that a proof of its Stop is told from
// another owner's.
func New(files repo.Lifecycle, history capability.ShellHistory) (*Service, error) {
	id, err := files.Identity()
	if err != nil {
		return nil, domain.Refused(err)
	}
	return &Service{files: files, history: history, id: id, turn: make(chan struct{}, 1), stopped: make(chan struct{})}, nil
}

// Revision is the order of what an owner is asked against its Stops: the
// owner's lifetime and the number of its newest Stop. Stop and Proof answer the
// current one; a preparation and a confirmation carry the one their asker
// saw last, so that neither speaks over a Stop its asker does not know of.
type Revision struct {
	Lifetime string
	Stop     int
}

// Member is one living process of a launch contract.
type Member struct {
	// turn guards the one departure.
	turn   chan struct{}
	left   bool
	marker string
	lock   repo.LifetimeLock
	err    error
}
