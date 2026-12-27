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

// The limits of the desktop's own Quit: the wait for the log's closing flush,
// for the answer to the close, for the engine to leave once its input ended,
// and for a killed engine to be reaped. A start has none: an engine that reads
// a long history is waited for.
const (
	flushLimit = time.Second
	drainLimit = 16 * time.Second
	exitLimit  = 5 * time.Second
	reapLimit  = time.Second
)

// Dependencies are what the service needs from its caller.
type Dependencies struct {
	Engines client.EngineEntry
	Timers  client.Timers
}

// Service starts engines.
type Service struct{ deps Dependencies }

// New returns the service over its ports.
func New(deps Dependencies) *Service { return &Service{deps: deps} }

// StartCommand names what the engine serves and where its diagnostics go.
type StartCommand struct {
	StateDirectory, Home string
	Diagnostics          client.Diagnostics
}

// StartResult is one serving engine.
type StartResult struct {
	Session            *Session
	ProfileID, BuildID string
}

// Start starts an engine and waits until it serves. Ending ctx gives the start
// up: the engine is then asked nothing more, its input ends and it is waited
// for, and Start answers no result and, where the engine left cleanly, no
// failure.
func (s *Service) Start(ctx context.Context, command StartCommand) (*StartResult, error) {
	if ctx.Err() != nil {
		return nil, nil
	}
	engine, err := s.deps.Engines.Start(client.EngineLaunch{StateDirectory: command.StateDirectory, Home: command.Home, Diagnostics: command.Diagnostics})
	if err != nil {
		return nil, failure.Wrap(failure.Unavailable, CodeNotStarted, err)
	}
	session := &Session{engine: engine, timers: s.deps.Timers}
	identity, err := engine.Greet(ctx)
	if err == nil {
		return &StartResult{Session: session, ProfileID: identity.ProfileID, BuildID: identity.BuildID}, nil
	}
	left := session.leave()
	switch {
	// An engine that had to be killed may have held the profile: why it did not
	// serve says less than that.
	case left == forced, ctx.Err() != nil && left != clean:
		return nil, failure.New(failure.Unknown, CodeUnconfirmed)
	case ctx.Err() != nil:
		return nil, nil
	}
	return nil, failure.Wrap(failure.Refused, refusal(err, engine), err)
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
}

// Over is closed when the engine's process left.
func (s *Session) Over() <-chan struct{} { return s.engine.Exited() }

// EndCommand asks for the orderly end.
type EndCommand struct{}

// EndResult is an orderly end: the close was confirmed and the engine left by
// itself with success.
type EndResult struct{}

// End ends the engine as the desktop's Quit ends one: the closing flush of the
// operations log, the close of the session, the end of the input and the exit.
// Each is sent once. An engine that had already left is reported as such.
func (s *Session) End(ctx context.Context, _ EndCommand) (*EndResult, error) {
	select {
	case <-s.engine.Exited():
		s.engine.CloseInput()
		return nil, failure.New(failure.Unknown, CodeEnded)
	default:
	}
	// A flush that fails holds nothing back, as in the desktop.
	_ = s.within(ctx, flushLimit, s.engine.Flush)
	drained := s.within(ctx, drainLimit, s.engine.Drain)
	if left := s.leave(); drained != nil || left != clean {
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
