package dispatch

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// OpenCommand names the launch file the engine published.
type OpenCommand struct{ File string }

// OpenResult holds the joined session.
type OpenResult struct{ Session *Session }

// Open loads the launch file, opens the one connection, joins and opens the
// tools. It answers a session that has joined. A failure leaves nothing behind.
func (s *Service) Open(ctx context.Context, command OpenCommand) (*OpenResult, error) {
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
	session.tools, session.settle, err = s.dependencies.Tools.Open(ctx, capability.ToolSession{Launch: launch, Member: tracked{member, session}, Gate: gate{}})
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
	return &OpenResult{Session: session}, nil
}
