package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// StartCommand is the owner's start of the connector, or its repair. Launch is the
// first start of a host without a window, which the withdrawal of the folders
// that are gone precedes. Resume is the folder flow's of the window, which no
// owner pressed: it gives back what a change ended, once, and ends no Stop of
// his.
type StartCommand struct {
	Repair, Launch, Resume bool
	// ownerStops binds a guide's Resume to the owner's word when it began.
	ownerStops *uint64
}

// Start takes the connector over from the launch's own resume and runs one start
// to its recorded end. A Stop withdraws it, and refuses it while under way.
func (s *Capability) Start(ctx context.Context, command StartCommand) connectiondomain.Outcome {
	mine, done, begins := s.begin(ctx, false)
	if !begins {
		return connectiondomain.Refused(connector.RefusedRunning)
	}
	out := s.start(mine, command, done)
	return s.final(mine, out)
}

func (s *Capability) start(mine *begun, command StartCommand, done func()) connectiondomain.Outcome {
	defer done()
	if command.ownerStops != nil && *command.ownerStops != mine.ownerStops {
		return connectiondomain.Refused(connector.RefusedDisconnected)
	}
	s.overtake()
	ctx := mine.ctx
	if s.deps.Desktop.Facts().Closed {
		return connectiondomain.Refused(connector.RefusedAuthority)
	}
	if command.Resume {
		if refusal := s.deps.Resume.GivesBack(); refusal != "" {
			return connectiondomain.Refused(refusal)
		}
		if ctx.Err() != nil {
			return connectiondomain.Refused(connector.RefusedDisconnected)
		}
		defer s.commanded(ctx)()
		answer := s.deps.Starts.Start(ctx, capability.ConnectionStart{Change: true})
		s.started(answer)
		return answered(answer)
	}
	if command.Launch {
		if held := s.withheld(ctx); held != nil {
			return *held
		}
	}
	defer s.commanded(ctx)()
	return answered(s.run(mine, command.Repair, false))
}

// begin registers one start of the owner, which a Stop then finds. Of those that
// save and connect there is one at a time.
func (s *Capability) begin(ctx context.Context, connects bool) (*begun, func(), bool) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.closed || s.stopping > 0 || connects && s.connecting {
		return nil, nil, false
	}
	mine := &begun{ownerStops: s.ownerStops}
	mine.word, mine.contradict = context.WithCancel(ctx)
	mine.ctx, mine.cancel = context.WithCancel(mine.word)
	s.starts[mine] = struct{}{}
	s.connecting = s.connecting || connects
	return mine, func() {
		s.mu.lock()
		delete(s.starts, mine)
		s.connecting = s.connecting && !connects
		s.mu.unlock()
		mine.contradict()
	}, true
}

// withheld withdraws the checks of the approved folders that are gone and answers
// what keeps the start back: the withdrawal that is not settled, with its own
// code, or a Stop or a Quit that began meanwhile.
func (s *Capability) withheld(ctx context.Context) *connectiondomain.Outcome {
	folders := s.deps.Folders.Withdraw(ctx)
	var held connectiondomain.Outcome
	switch {
	case folders.Status != Done:
		held = connectiondomain.Outcome{Status: folders.Status, Code: folders.Code}
	case !folders.Settled:
		held = connectiondomain.Outcome{Status: Unknown}
	case ctx.Err() != nil || s.deps.Desktop.Facts().Closed:
		held = connectiondomain.Refused(connector.RefusedAuthority)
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
	s.deps.Starts.Signal(context.WithoutCancel(ctx), capability.ConnectionChanging)
	s.move()
	return func() {
		s.deps.Resume.Answered()
		s.move()
		s.check()
	}
}

// run makes one start of the owner's own and takes up its answer. One that was
// not refused is his word over a Stop of his that was not saved.
func (s *Capability) run(mine *begun, repair, held bool) capability.ConnectionAnswer {
	answer := s.deps.Starts.Start(mine.ctx, capability.ConnectionStart{Repair: repair, Held: held})
	s.started(answer)
	if answer.Status != Refused {
		s.deps.Resume.Started(mine.word)
	}
	return answer
}
