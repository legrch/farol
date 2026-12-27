// Package dispatch runs the tool calls of one connector connection: it joins as
// a member, decides what a call may do and what its outcome counts as, and
// leaves once with the word on every effect that has no known outcome.
package dispatch

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// The engine answers a join and a leave within the first bound, or it does not
// answer at all.
const memberWithin = 18 * time.Second

// Dependencies are what the service needs. All are required.
type Dependencies struct {
	Entry  client.MemberEntry
	Tools  capability.ToolEntry
	Timers client.Timers
}

// Service starts sessions.
type Service struct{ dependencies Dependencies }

// New returns a service over its dependencies.
func New(dependencies Dependencies) *Service { return &Service{dependencies: dependencies} }

// StartCommand names the launch file the engine published.
type StartCommand struct{ File string }

// StartResult is a session that has joined.
type StartResult struct{ Session *Session }

// Start loads the launch file, opens the one connection, joins and opens the
// tools. A failure leaves nothing behind.
func (s *Service) Start(ctx context.Context, command StartCommand) (*StartResult, error) {
	launch, err := s.dependencies.Entry.Load(command.File)
	if err != nil {
		return nil, err
	}
	member, err := s.dependencies.Entry.Open(ctx, launch.Opened.Endpoint)
	if err != nil {
		return nil, err
	}
	session := &Session{
		member: member, timers: s.dependencies.Timers, ctx: context.WithoutCancel(ctx),
		late: make(chan struct{}), idle: make(chan struct{}), watched: make(chan struct{}),
		calls: map[*Call]struct{}{}, sent: map[string]*mark{},
	}
	session.serving, session.end = context.WithCancel(session.ctx)
	if err := session.join(ctx, launch.SHA256); err != nil {
		_ = member.Close()
		return nil, err
	}
	session.tools, session.settle, err = s.dependencies.Tools.Open(ctx, capability.ToolSession{
		Binding: launch.Opened.Endpoint.Binding, Execution: launch.Opened.Execution,
		ChallengeSHA256: launch.ChallengeSHA256, Member: member, Gate: session,
	})
	if err != nil {
		// Nothing was asked of the engine that could be unresolved.
		_, _ = session.leave(false)
		_ = member.Close()
		return nil, err
	}
	go session.watch()
	return &StartResult{Session: session}, nil
}

// within bounds a context by a timer of the port. stop releases both.
func within(ctx context.Context, timers client.Timers, bound time.Duration) (bounded context.Context, stop func()) {
	bounded, cancel := context.WithCancel(ctx)
	due, withdraw := timers.Timer(bound)
	go func() {
		select {
		case <-due:
			cancel()
		case <-bounded.Done():
		}
	}()
	return bounded, func() {
		withdraw()
		cancel()
	}
}
