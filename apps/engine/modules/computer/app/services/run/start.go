// Package run holds the order of the steps and their time limits of an engine
// that runs without a desktop: its start, and the orderly end that leaves a
// profile the next host opens normally.
package run

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// StartEngineCommand names what the engine serves.
type StartEngineCommand struct {
	StateDirectory string
	Home           string
	// Connect starts the connector that the profile has saved. Tunnel is the path
	// of the tunnel client to save and run in place of its own, empty for that.
	Connect bool
	Tunnel  string
}

// StartEngineResult is one serving engine.
type StartEngineResult struct {
	Session   *Session
	ProfileID string
	BuildID   string
}

// StartEngine starts an engine and waits until it serves. Ending ctx gives the start
// up: the engine is then asked nothing more, its input ends and it is waited
// for, and Start answers no result and, where the engine left cleanly, no
// failure. An engine that serves is not left without the connector it was
// started for: it is ended in order, and Start fails with the start's code.
func (h Host) StartEngine(ctx context.Context, cmd StartEngineCommand) (*StartEngineResult, error) {
	s := h.s
	if ctx.Err() != nil {
		return nil, nil
	}
	facts := clientport.HostFacts{Home: cmd.Home}
	if cmd.Tunnel != "" {
		named, err := s.deps.Programs.Named(cmd.Tunnel)
		if err != nil {
			return nil, err
		}
		facts.Tunnel = named
	}
	engine, err := s.deps.Engines.Start(clientport.EngineLaunch{
		StateDirectory: cmd.StateDirectory,
		Home:           cmd.Home,
		Diagnostics:    h.diagnostics,
	})
	if err != nil {
		return nil, failure.Wrap(failure.Unavailable, codeNotStarted, err)
	}
	session := &Session{
		engine: engine,
		timers: s.deps.Timers,
		now:    s.deps.Now,
	}
	identity, err := engine.Greet(ctx)
	if err != nil {
		return nil, session.unserved(ctx, failure.Of(err), err)
	}
	if cmd.Connect {
		if err := session.connect(ctx, facts); err != nil {
			return nil, session.unconnected(ctx, err)
		}
	}
	return &StartEngineResult{
		Session:   session,
		ProfileID: identity.ProfileID,
		BuildID:   identity.BuildID,
	}, nil
}

// unconnected ends an engine that serves without its connector and answers why
// it did not start, nothing where ctx gave the start up and the end is orderly.
func (s *Session) unconnected(ctx context.Context, cause error) error {
	// Read before the end, which takes its time: a signal that comes during it
	// does not undo a start that had failed.
	gaveUp := ctx.Err() != nil && errors.Is(cause, ctx.Err())
	if errors.Is(cause, clientport.ErrEngineSilent) {
		return s.unserved(ctx, failure.Unknown, cause)
	}
	if err := s.EndEngine(context.WithoutCancel(ctx)); err != nil || gaveUp {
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

// refusal is why an engine did not serve: the code of its answer, else the one
// it left behind, else that it ended or that it refused without one.
func refusal(err error, engine clientport.Engine) string {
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
		return codeStartRefused
	}
	return codeEnded
}

// connect asks for what a start needs and then for the one start.
func (s *Session) connect(ctx context.Context, facts clientport.HostFacts) error {
	if err := s.engine.Prepare(ctx); err != nil {
		return err
	}
	s.facts = &facts
	if err := s.engine.Tell(ctx, facts); err != nil {
		return err
	}
	return s.engine.Connect(ctx)
}
