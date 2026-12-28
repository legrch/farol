// Package run holds the order of the steps and their time limits of an engine
// that runs without a desktop: its start, and the orderly end that leaves a
// profile the next host opens normally.
package run

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// The codes of the host's own failures. An engine that refuses a start keeps
// its own.
const (
	CodeNotStarted   = "RUN_ENGINE_NOT_STARTED"
	CodeEnded        = "RUN_ENGINE_ENDED"
	CodeStartRefused = "RUN_START_REFUSED"
	CodeUnconfirmed  = "RUN_END_UNCONFIRMED"
)

// The limits of the desktop's own Quit: the wait for the connector's stop, for
// the log's closing flush, for the answer to the close, for the engine to leave
// once its input ended, and for a killed engine to be reaped. A start has none:
// an engine that reads a long history is waited for, and a connector's start
// ends by the engine's own limits.
const (
	stopLimit  = 8 * time.Second
	flushLimit = time.Second
	drainLimit = 16 * time.Second
	// answerLimit is how long an answer may come after the engine's own limit.
	answerLimit = 2 * time.Second
	exitLimit   = 5 * time.Second
	reapLimit   = time.Second
)

// Dependencies are what the service needs from its caller.
type Dependencies struct {
	Engines  client.EngineEntry
	Programs client.TunnelPrograms
	Timers   client.Timers
	Now      func() time.Time
}

// Service starts engines.
type Service struct{ deps Dependencies }

// New returns the service over its ports.
func New(deps Dependencies) *Service { return &Service{deps: deps} }

// StartCommand names what the engine serves.
type StartCommand struct {
	StateDirectory, Home string
	// Connect starts the connector that the profile has saved. Tunnel is the path
	// of the tunnel client to save and run in place of its own, empty for that.
	Connect bool
	Tunnel  string
}

// StartResult is one serving engine.
type StartResult struct {
	Session            *Session
	ProfileID, BuildID string
}

// Host starts the engines of one caller, whose diagnostics go to one writer.
type Host struct {
	s           *Service
	diagnostics client.Diagnostics
}

// For binds where the diagnostics of the engines go.
func For(s *Service, diagnostics client.Diagnostics) Host {
	return Host{s: s, diagnostics: diagnostics}
}

// Start starts an engine and waits until it serves. Ending ctx gives the start
// up: the engine is then asked nothing more, its input ends and it is waited
// for, and Start answers no result and, where the engine left cleanly, no
// failure. An engine that serves is not left without the connector it was
// started for: it is ended in order, and Start fails with the start's code.
func (h Host) Start(ctx context.Context, command StartCommand) (*StartResult, error) {
	s := h.s
	if ctx.Err() != nil {
		return nil, nil
	}
	facts := client.HostFacts{Home: command.Home}
	if command.Tunnel != "" {
		named, err := s.deps.Programs.Named(command.Tunnel)
		if err != nil {
			return nil, err
		}
		facts.Tunnel = named
	}
	engine, err := s.deps.Engines.Start(client.EngineLaunch{StateDirectory: command.StateDirectory, Home: command.Home, Diagnostics: h.diagnostics})
	if err != nil {
		return nil, failure.Wrap(failure.Unavailable, CodeNotStarted, err)
	}
	session := &Session{engine: engine, timers: s.deps.Timers, now: s.deps.Now}
	identity, err := engine.Greet(ctx)
	if err != nil {
		return nil, session.unserved(ctx, failure.Refused, err)
	}
	if command.Connect {
		if err := session.connect(ctx, facts); err != nil {
			return nil, session.unconnected(ctx, err)
		}
	}
	return &StartResult{Session: session, ProfileID: identity.ProfileID, BuildID: identity.BuildID}, nil
}

// unconnected ends an engine that serves without its connector and answers why
// it did not start, nothing where ctx gave the start up and the end is orderly.
func (s *Session) unconnected(ctx context.Context, cause error) error {
	// Read before the end, which takes its time: a signal that comes during it
	// does not undo a start that had failed.
	gaveUp := ctx.Err() != nil && errors.Is(cause, ctx.Err())
	if errors.Is(cause, client.ErrEngineSilent) {
		return s.unserved(ctx, failure.Unknown, cause)
	}
	if _, err := s.End(context.WithoutCancel(ctx), EndCommand{}); err != nil || gaveUp {
		return err
	}
	return failure.Wrap(failure.Of(cause), refusal(cause, s.engine), cause)
}

// unserved ends the input of an engine that does not serve, or no longer does,
// and answers why, nothing where ctx gave the start up and the engine left
// cleanly.
func (s *Session) unserved(ctx context.Context, kind failure.Kind, cause error) error {
	left := s.leave()
	switch {
	// An engine that had to be killed may have held the profile: why it did not
	// serve says less than that.
	case left == forced, ctx.Err() != nil && left != clean:
		return failure.New(failure.Unknown, CodeUnconfirmed)
	case ctx.Err() != nil:
		return nil
	}
	return failure.Wrap(kind, refusal(cause, s.engine), cause)
}

// codeForm is the form of a code an engine gives. Anything else could hold a path.
var codeForm = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// refusal is why an engine did not serve: the code of its answer, else the one
// it left behind, else that it ended or that it refused without one.
func refusal(err error, engine client.Engine) string {
	var said *failure.Error
	answered := errors.As(err, &said)
	if answered && codeForm.MatchString(said.Code()) {
		return said.Code()
	}
	select {
	case <-engine.Exited():
		if left := engine.Exit().Refusal; codeForm.MatchString(left) {
			return left
		}
	default:
	}
	if answered {
		return CodeStartRefused
	}
	return CodeEnded
}

// Session is one serving engine. It ends once.
type Session struct {
	engine client.Engine
	timers client.Timers
	now    func() time.Time
	// facts are what the engine was last told, nil while it was told nothing and
	// starts no connector.
	facts *client.HostFacts
}

// connect asks for what a start needs and then for the one start.
func (s *Session) connect(ctx context.Context, facts client.HostFacts) error {
	if err := s.engine.Prepare(ctx); err != nil {
		return err
	}
	s.facts = &facts
	if err := s.engine.Tell(ctx, facts); err != nil {
		return err
	}
	return s.engine.Connect(ctx)
}

// disconnect says that the host quits, which ends a start still under way, and
// stops the connector. A client that is not confirmed gone may still serve.
func (s *Session) disconnect(ctx context.Context) error {
	if s.facts == nil {
		return nil
	}
	quitting := *s.facts
	quitting.Quitting = true
	// The stop ends the start too, so its answer alone decides.
	_ = s.within(ctx, flushLimit, func(ctx context.Context) error { return s.engine.Tell(ctx, quitting) })
	until := s.now().Add(stopLimit)
	return s.within(ctx, stopLimit+answerLimit, func(ctx context.Context) error { return s.engine.Disconnect(ctx, until) })
}

// Over is closed when the engine's process left.
func (s *Session) Over() <-chan struct{} { return s.engine.Exited() }

// EndCommand asks for the orderly end.
type EndCommand struct{}

// EndResult is an orderly end: the close was confirmed and the engine left by
// itself with success.
type EndResult struct{}

// End ends the engine as the desktop's Quit ends one: the stop of the connector,
// where one was asked for, the closing flush of the operations log, the close of
// the session, the end of the input and the exit. Each is sent once. An engine
// that had already left is reported as such.
func (s *Session) End(ctx context.Context, _ EndCommand) (*EndResult, error) {
	select {
	case <-s.engine.Exited():
		s.engine.CloseInput()
		return nil, failure.New(failure.Unknown, CodeEnded)
	default:
	}
	stopped := s.disconnect(ctx)
	// A flush that fails holds nothing back, as in the desktop.
	_ = s.within(ctx, flushLimit, s.engine.Flush)
	drained := s.within(ctx, drainLimit, s.engine.Drain)
	if left := s.leave(); stopped != nil || drained != nil || left != clean {
		return nil, failure.New(failure.Unknown, CodeUnconfirmed)
	}
	return &EndResult{}, nil
}

// within makes one request under its own limit.
func (s *Session) within(ctx context.Context, limit time.Duration, request func(context.Context) error) error {
	bounded, cancel := context.WithCancel(ctx)
	defer cancel()
	expired, stop := s.timers.Timer(limit)
	defer stop()
	answered := make(chan error, 1)
	go func() { answered <- request(bounded) }()
	select {
	case err := <-answered:
		return err
	case <-expired:
		cancel()
		return <-answered
	}
}

// departure is how an engine left once its input ended.
type departure int

const (
	// clean: by itself with success.
	clean departure = iota
	// failed: by itself, with another exit code or by a signal.
	failed
	// forced: it was killed at the limit, and may not even be gone.
	forced
)

// leave ends the engine's input and waits for it, and kills it at the limit.
func (s *Session) leave() departure {
	s.engine.CloseInput()
	if s.exited(exitLimit) {
		if exit := s.engine.Exit(); exit.Code != 0 || exit.Signalled {
			return failed
		}
		return clean
	}
	s.engine.Kill()
	s.exited(reapLimit)
	return forced
}

// exited waits for the engine to leave for at most limit.
func (s *Session) exited(limit time.Duration) bool {
	expired, stop := s.timers.Timer(limit)
	defer stop()
	select {
	case <-s.engine.Exited():
		return true
	case <-expired:
		return false
	}
}
