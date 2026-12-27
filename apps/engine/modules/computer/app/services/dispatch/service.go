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

// Dependencies are what the service needs. All are required.
type Dependencies struct {
	Entry  client.MemberEntry
	Tools  capability.ToolEntry
	Timers client.Timers
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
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
	first := make(chan struct{})
	close(first)
	session := &Session{last: first,
		member: member, timers: s.dependencies.Timers, withTimeout: s.dependencies.WithTimeout, ctx: context.WithoutCancel(ctx),
		late: make(chan struct{}), idle: make(chan struct{}), watched: make(chan struct{}),
		mu: newLock(), calls: map[*Call]struct{}{}, sent: map[string]*mark{},
	}
	session.serving, session.end = context.WithCancel(session.ctx)
	if err := member.Join(ctx, launch.SHA256); err != nil {
		_ = member.Close()
		return nil, err
	}
	session.tools, session.settle, err = s.dependencies.Tools.Open(ctx, capability.ToolSession{Launch: launch, Member: tracked{member, session}, Gate: session})
	if err != nil {
		// Nothing was asked of the engine that could be unresolved.
		_, _ = session.leave(false)
		_ = member.Close()
		return nil, err
	}
	// A Stop is watched for before any call is served.
	asked := make(chan struct{}, 1)
	go session.watch(asked)
	select {
	case <-asked:
	case <-session.watched:
	}
	return &StartResult{Session: session}, nil
}
