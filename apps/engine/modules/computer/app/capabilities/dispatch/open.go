package dispatch

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Open loads the launch file, opens the one connection, joins and opens the
// tools. It answers a session that has joined. A failure leaves nothing behind.
func (c *Capability) Open(ctx context.Context, file string) (*Session, error) {
	launch, err := c.dependencies.Entry.Load(file)
	if err != nil {
		return nil, err
	}
	return c.open(ctx, launch, nil)
}

func (c *Capability) open(ctx context.Context, launch clientport.MemberLaunch, afterJoin func() error) (*Session, error) {
	member, err := c.dependencies.Entry.Open(ctx, launch.Opened.Endpoint)
	if err != nil {
		return nil, err
	}
	first := make(chan struct{})
	close(first)
	session := &Session{
		last:        first,
		member:      member,
		timers:      c.dependencies.Timers,
		withTimeout: c.dependencies.WithTimeout,
		ctx:         context.WithoutCancel(ctx),
		late:        make(chan struct{}),
		idle:        make(chan struct{}),
		watched:     make(chan struct{}),
		mu:          gate.New(),
		calls:       map[*Call]struct{}{},
		sent:        map[string]*mark{},
	}
	session.serving, session.end = context.WithCancel(session.ctx)
	if err := member.Join(ctx, launch.SHA256); err != nil {
		_ = member.Close()
		return nil, err
	}
	if afterJoin != nil {
		err = afterJoin()
	}
	var opened *capabilityport.ToolOpenResult
	if err == nil {
		opened, err = c.dependencies.Tools.Open(ctx, capabilityport.ToolSession{
			Launch: launch,
			Member: tracked{member, session},
			Gate:   passage{},
		})
	}
	if err != nil {
		// Nothing was asked of the engine that could be unresolved.
		_, _ = session.leave(false)
		_ = member.Close()
		return nil, err
	}
	session.tools, session.settle = opened.Registry, opened.Settle
	// A Stop is watched for before any call is served.
	asked := make(chan struct{}, 1)
	go session.watch(asked)
	select {
	case <-asked:
	case <-session.watched:
	}
	return session, nil
}
