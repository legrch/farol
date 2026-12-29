package fence

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// patience is how long a raise waits for another one.
const patience = 30 * time.Second

type Service struct {
	files    repo.Fence
	now      func() time.Time
	patience time.Duration

	// turn guards owned and readers: one value in it is the right to read or
	// change them.
	turn    chan struct{}
	owned   map[string]bool
	readers readers
	yield   time.Duration
	// draining says, under turn, that a drain takes or holds the fence.
	draining bool
}

func New(files repo.Fence, now func() time.Time) *Service {
	return &Service{files: files, now: now, patience: patience, turn: make(chan struct{}, 1), owned: map[string]bool{},
		readers: readers{under: map[*reader]struct{}{}, takers: map[*taker]struct{}{}}, yield: yield}
}
