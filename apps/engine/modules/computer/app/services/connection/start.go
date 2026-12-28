package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// StartCommand is the owner's start of the connector, or its repair. Launch is the
// first start of a host without a window, which the withdrawal of the folders
// that are gone precedes. Resume is the folder flow's of the window, which no
// owner pressed: it gives back what a change ended, once, and ends no Stop of
// his.
type StartCommand struct{ Repair, Launch, Resume bool }

// StartResult is its answer.
type StartResult struct{ Outcome }

// Start takes the connector over from the launch's own resume and runs one start
// to its recorded end. A Stop withdraws it, and refuses it while under way.
func (s *Service) Start(ctx context.Context, command StartCommand) (*StartResult, error) {
	mine, done, begins := s.begin(ctx, false)
	if !begins {
		return &StartResult{refused(connector.RefusedRunning)}, nil
	}
	defer done()
	s.overtake()
	ctx = mine.ctx
	if s.deps.Desktop.Closed() {
		return &StartResult{refused(connector.RefusedAuthority)}, nil
	}
	if command.Resume {
		if refusal := s.deps.Resume.GivesBack(); refusal != "" {
			return &StartResult{refused(refusal)}, nil
		}
		defer s.commanded(ctx)()
		answer := s.deps.Starts.Start(ctx, capability.ConnectionStart{Change: true})
		s.started(answer)
		return &StartResult{answered(answer)}, nil
	}
	if command.Launch {
		if held := s.withheld(ctx); held != nil {
			return &StartResult{*held}, nil
		}
	}
	defer s.commanded(ctx)()
	return &StartResult{answered(s.run(mine, command.Repair, false))}, nil
}

// withheld withdraws the checks of the approved folders that are gone and answers
// what keeps the start back: the withdrawal that is not settled, with its own
// code, or a Stop or a Quit that began meanwhile.
func (s *Service) withheld(ctx context.Context) *Outcome {
	folders := s.deps.Folders.Withdraw(ctx)
	var held Outcome
	switch {
	case folders.Status != Done:
		held = Outcome{Status: folders.Status, Code: folders.Code}
	case !folders.Settled:
		held = Outcome{Status: Unknown}
	case ctx.Err() != nil || s.deps.Desktop.Closed():
		held = refused(connector.RefusedAuthority)
	default:
		return nil
	}
	return &held
}

// commanded begins one command of the owner over the connector and answers its
// end.
func (s *Service) commanded(ctx context.Context) func() {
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
func (s *Service) run(mine *begun, repair, held bool) capability.ConnectionAnswer {
	answer := s.deps.Starts.Start(mine.ctx, capability.ConnectionStart{Repair: repair, Held: held})
	s.started(answer)
	if answer.Status != Refused {
		s.deps.Resume.Started(mine.word)
	}
	return answer
}

// Step is where saving and connecting ended.
type Step string

const (
	KeyAdmission     Step = "credential-admission"
	KeySaved         Step = "credentials"
	ConnectAdmission Step = "connection-admission"
	Connecting       Step = "connection"
	Connected        Step = "complete"
)

// ConnectCommand saves the tunnel and its key and starts the connector under the
// same hold. Recovery names the key change it means to settle, nil for none.
type ConnectCommand struct {
	TunnelID string
	Key      *connector.Secret
	Recovery *capability.KeyRecovery
}

// ConnectResult is its answer. The outcome is that of Step; every step before it
// is done. Recovery is what can still be settled of the key.
type ConnectResult struct {
	Outcome
	Step     Step
	Recovery *capability.KeyRecovery
}

// Connect runs both steps. A Stop withdraws the start, never a key change that
// was sent.
func (s *Service) Connect(ctx context.Context, command ConnectCommand) (*ConnectResult, error) {
	mine, done, begins := s.begin(ctx, true)
	if !begins {
		return &ConnectResult{Outcome: refused(connector.RefusedRunning), Step: KeyAdmission}, nil
	}
	defer done()
	s.overtake()
	ctx = mine.ctx
	if s.deps.Desktop.Closed() {
		return &ConnectResult{Outcome: refused(connector.RefusedAuthority), Step: KeyAdmission}, nil
	}
	release, denied := s.deps.Reservation.ReserveKeyChange(ctx)
	if release == nil {
		return &ConnectResult{Outcome: Outcome{Status: denied.Status, Code: denied.Code}, Step: KeyAdmission}, nil
	}
	// The end of the command looks again, so it comes after the release.
	defer s.commanded(ctx)()
	defer release()

	kept := context.WithoutCancel(ctx)
	before, readable := s.record(kept)
	saved := s.deps.Keys.Configure(kept, capability.KeyChange(command))
	result := &ConnectResult{Outcome: Outcome{Status: saved.Status, Code: saved.Code}, Step: KeySaved, Recovery: saved.Recovery}
	if saved.Status != Done {
		return result, nil
	}
	held, shown := s.record(kept)
	if !shown || held.Connector.TunnelID == nil || *held.Connector.TunnelID != command.TunnelID ||
		held.Connector.Credential != connector.CredentialStored {
		result.Outcome = Outcome{Status: Unknown, Code: codeStep}
		return result, nil
	}
	// Under one hold nothing else may change what the connector serves; a start
	// over another Computer than the one the owner saw is refused all the same.
	if !readable || held.Computer.Generation != before.Computer.Generation || ctx.Err() != nil || s.deps.Desktop.Closed() {
		result.Outcome, result.Step = refused(connector.RefusedAuthority), ConnectAdmission
		return result, nil
	}
	answer := s.run(mine, false, true)
	result.Outcome, result.Step = answered(answer), Connecting
	if result.Status == Done && result.Code == "" {
		result.Step = Connected
	}
	return result, nil
}

// record is the connector record of the shown document.
func (s *Service) record(ctx context.Context) (connector.Settings, bool) {
	shown := s.deps.Records.Current(ctx)
	if shown == nil {
		return connector.Settings{}, false
	}
	held, err := settings.Held(shown)
	return held, err == nil
}

// begun is one start of the owner. ctx ends with every Stop, and word, that it is
// his last one, with a Stop of his own alone.
type begun struct {
	ctx, word          context.Context
	cancel, contradict context.CancelFunc
}

// begin registers one start of the owner, which a Stop then finds. Of those that
// save and connect there is one at a time.
func (s *Service) begin(ctx context.Context, connects bool) (*begun, func(), bool) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.closed || s.stopping > 0 || connects && s.connecting {
		return nil, nil, false
	}
	mine := new(begun)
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

// withdraw ends every start of the owner under way. After a Stop of his own none
// of them is his last word any more. The caller holds mu.
func (s *Service) withdraw(owners bool) {
	for start := range s.starts {
		start.cancel()
		if owners {
			start.contradict()
		}
	}
}
