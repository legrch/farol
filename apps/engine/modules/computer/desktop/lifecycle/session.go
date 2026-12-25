// Package lifecycle is the desktop side of the Computer MCP lifetime: what one
// connector connection may call and what its end means. A connection is a
// member of the launch root: it joins before anything else, every call of it
// but the records of its own work runs inside the execution fence, and the core
// holds the shared lifetime for it until it leaves or ends.
package lifecycle

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	execution "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

const (
	// patience is how long one waiting read is held. The member asks again.
	patience = 5 * time.Second
	// watch is how often a waiting read and a search look for a Stop that another
	// owner of this launch root marked.
	watch = 250 * time.Millisecond
)

// records reports a call that records or flushes what a member did, with the
// owner names a record is told with. It starts no effect and finds nothing out,
// so neither a summary nor a Stop refuses it. Every call that is not named here
// runs inside the fence, a lookup in the operations log included.
func records(name string) bool {
	switch name {
	case "operation.log.append", "operation.log.labels", "operation.log.flush":
		return true
	}
	return false
}

// changes reports a call that changes a folder or starts a command. While an
// update holds the authority none begins.
func changes(name string) bool {
	switch name {
	case "computer.workspace.edit", "computer.workspace.write", "computer.workspace.remove", "computer.process.start":
		return true
	}
	return false
}

// Lifetime is the owner of the launch root's lifetime.
type Lifetime interface {
	Join(context.Context, app.JoinCommand) (*app.JoinResult, error)
	Leave(context.Context, app.LeaveCommand) (*app.LeaveResult, error)
	Drop(context.Context, app.DropCommand) (*app.DropResult, error)
	Observe(context.Context, app.ObserveQuery) (*app.ObserveResult, error)
}

// Fence admits one effect beside no summary-only phase.
type Fence interface {
	Acquire(context.Context, fence.AcquireCommand) (*fence.AcquireResult, error)
}

// Members admits the connections of one launch root. The zero value has none to
// admit to: every join is refused, and with it every call.
type Members struct {
	Lifetime Lifetime
	Fence    Fence
	// Work begins one change or command, false while an update holds the
	// authority. Nil where no update is ever asked of these members.
	Work func() (leave func(), begun bool)
	// Patience bounds one waiting read; zero is five seconds.
	Patience time.Duration
}

// Admit is the members of one launch root's owners. Without them there is no
// root to admit to.
func Admit(lifetime *app.Service, raised *fence.Service) Members {
	if lifetime == nil {
		return Members{}
	}
	return Members{Lifetime: lifetime, Fence: raised}
}

// session is the membership of one connection.
type session struct {
	owners Members

	mu     sync.Mutex
	member *app.Member
	left   bool
	// calls are the calls under way that a departure would leave behind.
	calls int
}

// Session is the method set of one connection over the shared one, and what
// runs once every call of that connection has returned.
func (m Members) Session(shared map[string]envelope.Method) (map[string]envelope.Method, func()) {
	s := &session{owners: m}
	methods := maps.Clone(shared)
	for name, method := range methods {
		switch {
		case records(name):
			method.Handle = s.counted(method.Handle)
		case name == "computer.workspace.search":
			method.Handle = s.counted(s.withdrawn(method.Handle))
		case method.Settles:
			method.Handle = s.counted(s.settling(method.Handle))
		case changes(name):
			method.Handle = s.counted(s.working(s.fenced(method.Handle, nil)))
		default:
			method.Handle = s.counted(s.fenced(method.Handle, nil))
		}
		methods[name] = method
	}
	methods["computer.member.join"] = envelope.Method{Handle: s.join}
	methods["computer.member.leave"] = envelope.Method{Handle: s.leave}
	methods["computer.member.observe"] = envelope.Method{Ahead: true, Handle: s.observe}
	return methods, s.end
}

type handler = func(context.Context, envelope.Request) (*envelope.Outcome, error)

// counted serves a call of a joined member only.
func (s *session) counted(next handler) handler {
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if !s.enter(1) {
			return answer(domain.ErrUnjoined)
		}
		defer s.enter(-1)
		return next(ctx, r)
	}
}

// working begins one change or command, or refuses it before anything of it is
// claimed or recorded.
func (s *session) working(next handler) handler {
	if s.owners.Work == nil {
		return next
	}
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		leave, begun := s.owners.Work()
		if !begun {
			return answer(domain.ErrUpdating)
		}
		defer leave()
		return next(ctx, r)
	}
}

// enter counts calls under way, and refuses a new one outside a membership.
func (s *session) enter(calls int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if calls > 0 && (s.member == nil || s.left) {
		return false
	}
	s.calls += calls
	return true
}

// stopping reports a standing Stop. A marker that cannot be read counts as one.
func (s *session) stopping(ctx context.Context) bool {
	now, err := s.owners.Lifetime.Observe(ctx, app.ObserveQuery{})
	return err != nil || now.Stopping
}

// fenced runs one call inside the execution fence. A Stop that stands before
// it is dispatched refuses it; one that arrives while it runs leaves its
// outcome unknown, unless it is a change that was told of the Stop and says that
// itself. giveWay is set for a call that only reads.
func (s *session) fenced(next handler, giveWay func(error)) handler {
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if s.stopping(ctx) {
			return answer(domain.ErrStopping)
		}
		held, err := s.owners.Fence.Acquire(ctx, fence.AcquireCommand{GiveWay: giveWay})
		if err != nil {
			return answer(err)
		}
		// Given up once, also when the call panics.
		defer func() { _ = held.Lock.Release() }()
		// A Stop may have arrived while the fence was awaited.
		if s.stopping(ctx) {
			if held.Lock.Release() != nil {
				return answer(execution.ErrRelease)
			}
			return answer(domain.ErrStopping)
		}
		out, err := next(envelope.WithStop(ctx, s.stopping), r)
		if held.Lock.Release() != nil {
			return answer(execution.ErrRelease)
		}
		if says := r.Ending != nil && r.OperationID != ""; !says && s.stopping(ctx) {
			return answer(domain.ErrOvertaken)
		}
		return out, err
	}
}

// settling runs a call that ends its own wait at a Stop, and tells it of one.
// Its context stays: a change still has to store and to answer what it knows.
func (s *session) settling(next handler) handler {
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		now, err := s.owners.Lifetime.Observe(ctx, app.ObserveQuery{})
		if err != nil {
			return answer(domain.ErrStopping)
		}
		waiting, over := context.WithCancel(ctx)
		defer over()
		ending := make(chan struct{})
		r.Ending = ending
		go s.endAtStop(waiting, now.Raised, func() { close(ending) })
		return s.fenced(next, nil)(ctx, r)
	}
}

// withdrawn runs a search inside the fence and ends it at a Stop, or for
// whoever takes the fence alone. A search may wait for its place and scans for
// seconds, holding the fence and the membership they wait for. It reads only, so
// they come first: the search is refused with the reason and nothing it found
// is disclosed.
func (s *session) withdrawn(next handler) handler {
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		now, err := s.owners.Lifetime.Observe(ctx, app.ObserveQuery{})
		if err != nil {
			return answer(domain.ErrStopping)
		}
		searching, end := context.WithCancelCause(ctx)
		defer end(nil)
		go s.endAtStop(searching, now.Raised, func() { end(domain.ErrStopping) })
		out, err := s.fenced(next, end)(searching, r)
		// An admission that was not given up is said whatever else happened; it
		// carries nothing of the search.
		if out != nil && out.Code == execution.ErrRelease.Code() {
			return out, err
		}
		if s.stopping(ctx) {
			return answer(domain.ErrStopping)
		}
		var why *failure.Error
		if errors.As(context.Cause(searching), &why) {
			return answer(why)
		}
		return out, err
	}
}

// endAtStop calls end once a Stop stands, and returns with ctx. Another owner's
// Stop is only its marker, so that is looked at as well.
func (s *session) endAtStop(ctx context.Context, raised <-chan struct{}, end func()) {
	look := time.NewTicker(watch)
	defer look.Stop()
	for {
		select {
		case <-raised:
		case <-look.C:
			if !s.stopping(ctx) {
				continue
			}
		case <-ctx.Done():
			return
		}
		end()
		return
	}
}

// join is the first call of a connection, with the digest of the launch file it
// serves.
func (s *session) join(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerMemberJoin
	if !envelope.DecodeRead(r, "ComputerMemberJoin", &body) {
		return envelope.InvalidRequest()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.member != nil || s.left:
		return answer(domain.ErrJoined)
	case s.owners.Lifetime == nil:
		return answer(domain.ErrAbsent)
	}
	joined, err := s.owners.Lifetime.Join(ctx, app.JoinCommand{Digest: body.Digest})
	if err != nil {
		return answer(err)
	}
	s.member = joined.Member
	return envelope.ShapedResult("Empty", wire.Empty{}, nil)
}

// leave is the last call of a member. It is refused under the member's own
// calls: the lifetime is held until they have returned.
func (s *session) leave(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerMemberLeave
	if !envelope.DecodeRead(r, "ComputerMemberLeave", &body) {
		return envelope.InvalidRequest()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.member == nil || s.left:
		return answer(domain.ErrUnjoined)
	case s.calls > 0:
		return answer(domain.ErrBusy)
	}
	s.left = true
	if _, err := s.owners.Lifetime.Leave(ctx, app.LeaveCommand{Member: s.member, EffectsUnresolved: body.EffectsUnresolved}); err != nil {
		return answer(err)
	}
	return envelope.ShapedResult("Empty", wire.Empty{}, nil)
}

// observe is the waiting read by which a Stop reaches the member. It is served
// Ahead, so a member hears a Stop whatever it has under way.
func (s *session) observe(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	if !envelope.DecodeRead(r, "Empty", &wire.Empty{}) {
		return envelope.InvalidRequest()
	}
	s.mu.Lock()
	member := s.member != nil && !s.left
	s.mu.Unlock()
	if !member {
		return answer(domain.ErrUnjoined)
	}
	wait := s.owners.Patience
	if wait <= 0 {
		wait = patience
	}
	over := time.NewTimer(wait)
	defer over.Stop()
	look := time.NewTicker(watch)
	defer look.Stop()
	for {
		now, err := s.owners.Lifetime.Observe(ctx, app.ObserveQuery{})
		if err != nil {
			return answer(err)
		}
		if now.Stopping {
			return state(true)
		}
		select {
		case <-now.Raised:
		case <-look.C:
		case <-over.C:
			return state(false)
		case <-ctx.Done():
			return answer(domain.Refused(ctx.Err()))
		}
	}
}

func state(stopping bool) (*envelope.Outcome, error) {
	return envelope.ShapedResult("ComputerMemberState", wire.ComputerMemberState{Stopping: stopping}, nil)
}

// end is a connection that is gone, with every call of it returned. One that
// did not leave, or whose departure was not recorded, is a member that crashed:
// its marker stays as history and its hold on the lifetime goes.
func (s *session) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.member == nil {
		return
	}
	s.left = true
	// There is no caller left to tell.
	_, _ = s.owners.Lifetime.Drop(context.Background(), app.DropCommand{Member: s.member})
}

// answer is the outcome of a classified failure, its code kept also when what
// happened is unknown.
func answer(err error) (*envelope.Outcome, error) {
	var known *failure.Error
	if !errors.As(err, &known) {
		return nil, err
	}
	status := "unknown"
	switch failure.Of(err) {
	case failure.Refused:
		status = "refused"
	case failure.Unavailable:
		status = "unavailable"
	}
	return &envelope.Outcome{Status: status, Code: known.Code()}, nil
}
