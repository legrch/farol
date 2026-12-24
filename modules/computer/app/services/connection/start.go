package connection

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// StartCommand is the owner's start of the connector, or its repair.
type StartCommand struct{ Repair bool }

// StartResult is its answer.
type StartResult struct{ Outcome }

// Start takes the connector over from the launch's own resume and runs one start
// to its recorded end. A Stop withdraws it, and refuses it while under way.
func (s *Service) Start(ctx context.Context, command StartCommand) (*StartResult, error) {
	ctx, done, stops, begins := s.begin(ctx, false)
	if !begins {
		return &StartResult{refused(connector.RefusedRunning)}, nil
	}
	defer done()
	if s.deps.Desktop.Closed() {
		return &StartResult{refused(connector.RefusedAuthority)}, nil
	}
	defer s.commanded(ctx)()
	result := &StartResult{answered(s.deps.Starts.Start(ctx, command.Repair, false))}
	s.connected(context.WithoutCancel(ctx), result.Status, stops)
	return result, nil
}

// commanded begins one command of the owner over the connector and answers its
// end.
func (s *Service) commanded(ctx context.Context) func() {
	s.deps.Resume.Supersede()
	s.deps.Starts.Signal(context.WithoutCancel(ctx), capability.ConnectionChanging)
	s.move()
	return func() {
		s.deps.Resume.Answered()
		s.move()
		s.check()
	}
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
	ctx, done, stops, begins := s.begin(ctx, true)
	if !begins {
		return &ConnectResult{Outcome: refused(connector.RefusedRunning), Step: KeyAdmission}, nil
	}
	defer done()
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
	result.Outcome, result.Step = answered(s.deps.Starts.Start(ctx, false, true)), Connecting
	s.connected(kept, result.Status, stops)
	if result.Status == Done && result.Code == "" {
		result.Step = Connected
	}
	return result, nil
}

// connected removes the mark of an earlier Stop once a start of the owner is
// done: he asked for the connector again. A Stop taken since that start began
// keeps its own.
func (s *Service) connected(ctx context.Context, status Status, seen uint64) {
	if status != Done {
		return
	}
	s.marking.lock()
	defer s.marking.unlock()
	s.mu.lock()
	stopped := s.stops != seen
	s.mu.unlock()
	if !stopped {
		_ = s.deps.Marks.ClearOwnerStop(ctx)
	}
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

// begun is the withdrawal of one start of the owner.
type begun struct{ cancel context.CancelFunc }

// begin registers one start of the owner, which a Stop then finds, and answers
// the Stops taken before it. Of those that save and connect there is one at a
// time.
func (s *Service) begin(ctx context.Context, connects bool) (context.Context, func(), uint64, bool) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.closed || s.stopping > 0 || connects && s.connecting {
		return ctx, nil, 0, false
	}
	own, cancel := context.WithCancel(ctx)
	mine := &begun{cancel}
	s.starts[mine] = struct{}{}
	s.connecting = s.connecting || connects
	return own, func() {
		s.mu.lock()
		delete(s.starts, mine)
		s.connecting = s.connecting && !connects
		s.mu.unlock()
		cancel()
	}, s.stops, true
}

// withdraw ends every start of the owner under way. The caller holds mu.
func (s *Service) withdraw() {
	for start := range s.starts {
		start.cancel()
	}
}
