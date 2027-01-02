package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

// StartCommand is the owner's start of the connector, or its repair. Launch is the
// first start of a host without a window, which the withdrawal of the folders
// that are gone precedes. Resume is the folder flow's of the window, which no
// owner pressed: it gives back what a change ended, once, and ends no Stop of
// his.
type StartCommand struct {
	Repair bool
	Launch bool
	Resume bool
	// ownerStops binds a guide's Resume to the owner's word when it began.
	ownerStops *uint64
}

// Start takes the connector over from the launch's own resume and runs one start
// to its recorded end. A Stop withdraws it, and refuses it while under way.
func (s *Capability) Start(ctx context.Context, cmd StartCommand) connection.Outcome {
	mine, done, begins := s.begin(ctx, false)
	if !begins {
		return connection.Refused(domain.ErrConnectorRunning)
	}
	out := s.start(mine, cmd, done)
	return s.final(mine, out)
}

func (s *Capability) start(mine *begun, cmd StartCommand, done func()) connection.Outcome {
	defer done()
	if cmd.ownerStops != nil && *cmd.ownerStops != mine.ownerStops {
		return connection.Refused(domain.ErrConnectorDisconnected)
	}
	s.overtake()
	ctx := mine.ctx
	if s.deps.Desktop.Facts().Closed {
		return connection.Refused(domain.ErrConnectorAuthority)
	}
	if cmd.Resume {
		if refusal := s.deps.Resume.GivesBack(); refusal != "" {
			return connection.Refused(refusal)
		}
		if ctx.Err() != nil {
			return connection.Refused(domain.ErrConnectorDisconnected)
		}
		defer s.commanded(ctx)()
		answer := s.deps.Starts.Start(ctx, capabilityport.ConnectionStart{Change: true})
		s.started(answer)
		return answered(answer)
	}
	if cmd.Launch {
		if held := s.withheld(ctx); held != nil {
			return *held
		}
	}
	defer s.commanded(ctx)()
	return answered(s.run(mine, cmd.Repair, false))
}

// begin registers one start of the owner, which a Stop then finds. Of those that
// save and connect there is one at a time.
func (s *Capability) begin(ctx context.Context, connects bool) (*begun, func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.stopping > 0 || connects && s.connecting {
		return nil, nil, false
	}
	mine := &begun{ownerStops: s.ownerStops}
	mine.word, mine.contradict = context.WithCancel(ctx)
	mine.ctx, mine.cancel = context.WithCancel(mine.word)
	s.starts[mine] = struct{}{}
	s.connecting = s.connecting || connects
	return mine, func() {
		s.mu.Lock()
		delete(s.starts, mine)
		s.connecting = s.connecting && !connects
		s.mu.Unlock()
		mine.contradict()
	}, true
}

// withheld withdraws the checks of the approved folders that are gone and answers
// what keeps the start back: the withdrawal that is not settled, with its own
// code, or a Stop or a Quit that began meanwhile.
func (s *Capability) withheld(ctx context.Context) *connection.Outcome {
	folders := s.deps.Folders.Withdraw(ctx)
	var held connection.Outcome
	switch {
	case folders.Status != Done:
		held = connection.Outcome{
			Status: folders.Status,
			Code:   folders.Code,
		}
	case !folders.Settled:
		held = connection.Outcome{Status: Unknown}
	case ctx.Err() != nil || s.deps.Desktop.Facts().Closed:
		held = connection.Refused(domain.ErrConnectorAuthority)
	default:
		return nil
	}
	return &held
}

// commanded begins one command of the owner over the connector and answers its
// end.
func (s *Capability) commanded(ctx context.Context) func() {
	s.cancelOwed()
	s.deps.Resume.Supersede()
	s.deps.Starts.Signal(context.WithoutCancel(ctx), capabilityport.ConnectionChanging)
	s.move()
	return func() {
		s.deps.Resume.Answered()
		s.move()
		s.check()
	}
}

// run makes one start of the owner's own and takes up its answer. One that was
// not refused is his word over a Stop of his that was not saved.
func (s *Capability) run(mine *begun, repair, held bool) capabilityport.ConnectionAnswer {
	answer := s.deps.Starts.Start(mine.ctx, capabilityport.ConnectionStart{
		Repair: repair,
		Held:   held,
	})
	s.started(answer)
	if answer.Status != Refused {
		s.deps.Resume.Started(mine.word)
	}
	return answer
}
