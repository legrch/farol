//go:build unix

package tunnel

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/argument"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/process"
)

const withdrawn = "CONNECTOR_ADMISSION_WITHDRAWN"

var (
	errWithdrawn = failure.New(failure.Refused, withdrawn)
	// The same withdrawal after the start: the tunnel runs.
	errInterrupted       = failure.New(failure.Unknown, withdrawn)
	errExecutableInvalid = failure.New(failure.Refused, "CONNECTOR_EXECUTABLE_INVALID")
	errStartInput        = failure.New(failure.Refused, "CONNECTOR_START_INPUT_INVALID")
	errAlreadyRunning    = failure.New(failure.Refused, "CONNECTOR_ALREADY_RUNNING")
	// A client this process does not own holds the lock: nothing is run, and
	// whether that client ever ends is not known.
	errClientHeld = failure.New(failure.Unknown, clientport.TunnelEarlierClient)
)

// Start starts the tunnel and waits for its readiness. Ending the wait through
// ctx or Check leaves the tunnel running for Stop.
func (s *Client) Start(ctx context.Context, start clientport.TunnelStart) (*clientport.TunnelStarted, error) {
	r, result, err := s.launch(ctx, start)
	if r == nil {
		return result, err
	}
	return s.await(ctx, r, start.Check)
}

// launch spawns the group and registers it. It returns the run to wait for, or
// the start's final answer.
func (s *Client) launch(ctx context.Context, start clientport.TunnelStart) (*run, *clientport.TunnelStarted, error) {
	preparation, withdraw := context.WithCancel(ctx)
	defer withdraw()
	// A start whose outcome is unknown is not authority for another one, so
	// every later caller gets its identity, whatever it asks for.
	held, unresolved, err := s.claimStart(withdraw)
	if held == nil {
		return nil, unresolved, err
	}
	// The gate opens only after what this start came to is recorded.
	defer s.release(held)
	attempt, lock, err := s.prepare(preparation, held, start)
	// The spawned client has its own copy. Ours is closed, never unlocked, so
	// that the lock ends with the last of the client's.
	if lock != nil {
		defer lock.Close()
	}
	// A start that Stop withdrew spawns nothing, whatever its preparation said.
	if !s.dispatch(held) {
		return nil, nil, errWithdrawn
	}
	if lock == nil {
		return nil, attempt, err
	}
	root := s.config.Root
	for _, path := range []string{place.HealthURLFile(root), place.PidFile(root)} {
		if err := place.RemoveRuntimeFile(path); err != nil {
			return nil, nil, err
		}
	}
	arguments := argument.RunArguments(place.ProfileRoot(root), place.HealthURLFile(root), place.PidFile(root))
	startCommand := s.command(start.Executable.Path, arguments, 0)
	startCommand.Lock = lock
	started, err := s.system.spawn(s.config.Anchor, startCommand)
	if err != nil {
		if failure.Of(err) == failure.Unknown {
			attempt.Outcome = clientport.TunnelUnknown
			s.mutex.Lock()
			uncertain := *attempt
			s.uncertain = &uncertain
			s.mutex.Unlock()
		}
		return nil, attempt, nil
	}
	r := &run{
		process:    started,
		generation: attempt.RuntimeGeneration,
		observed:   make(chan struct{}),
		watched:    make(chan struct{}),
		life:       newLifetime(),
	}
	s.mutex.Lock()
	s.current = r
	s.mutex.Unlock()
	go s.watch(r)
	return r, nil, nil
}

// prepare is everything before the one attempt. It may take long and call out,
// so it holds the claim and no mutex, and it touches nothing a later start owns.
// It permits the attempt by handing over the client's taken lock; without one,
// its other two results are the start's answer.
func (s *Client) prepare(ctx context.Context, held *claim, start clientport.TunnelStart) (attempt *clientport.TunnelStarted, lock *os.File, err error) {
	if !admitted(ctx, start.Check) {
		return nil, nil, errWithdrawn
	}
	if err := validateStart(start); err != nil {
		return nil, nil, err
	}
	if s.State().Running {
		return nil, nil, errAlreadyRunning
	}
	if err := place.EnsureRoots(s.config.Root); err != nil {
		return nil, nil, err
	}
	id, err := nonce()
	if err != nil {
		return nil, nil, process.ErrNotStarted
	}
	attempt = &clientport.TunnelStarted{
		Outcome:           clientport.TunnelUnreachable,
		RuntimeGeneration: deriveGeneration(id, start),
		Code:              clientport.TunnelStartFailed,
	}
	if !admitted(ctx, start.Check) {
		return nil, nil, errWithdrawn
	}
	taken, err := s.awaitLock(ctx, start.Check, start.Wait)
	if err != nil {
		return nil, nil, err
	}
	// Only a permitted attempt is handed the lock.
	defer func() {
		if lock == nil {
			_ = taken.Close()
		}
	}()
	if !s.keep(held, taken) {
		return nil, nil, errWithdrawn
	}
	// The app's execution resources are checked after that wait, right before
	// the spawn.
	if !admitted(ctx, start.Recheck) {
		// A read that the start's withdrawal ended says nothing of the resources.
		if !admitted(ctx, start.Wait) {
			return nil, nil, errWithdrawn
		}
		return attempt, nil, nil
	}
	if err := executable.Verify(start.Executable); err != nil {
		return nil, nil, err
	}
	if !admitted(ctx, start.Check) {
		return attempt, nil, nil
	}
	// The last question to the caller before the one attempt.
	if !admitted(ctx, start.Confirm) {
		return nil, nil, errWithdrawn
	}
	return attempt, taken, nil
}

// awaitLock takes the lock the next client inherits. A backend that was killed
// loses its own locks before its anchor has ended the group, so an earlier
// client may still be at work: its end is waited for, a bounded time. Both
// questions are asked after every wait.
func (s *Client) awaitLock(ctx context.Context, check, wait func(context.Context) error) (*os.File, error) {
	deadline := s.system.now().Add(s.limits.held)
	for {
		lock, err := place.TryLock(place.LockFile(s.config.Root))
		if lock != nil || err != nil {
			return lock, err
		}
		if !s.system.now().Before(deadline) {
			return nil, errClientHeld
		}
		select {
		case <-ctx.Done():
		case <-s.system.after(s.limits.poll):
		}
		if !admitted(ctx, check) || !admitted(ctx, wait) {
			return nil, errWithdrawn
		}
	}
}

// await observes one run until it is ready, ended, superseded by a Stop or out
// of time.
func (s *Client) await(ctx context.Context, r *run, check func(context.Context) error) (*clientport.TunnelStarted, error) {
	result := func(outcome clientport.StartStatus, code string) *clientport.TunnelStarted {
		return &clientport.TunnelStarted{
			Outcome:           outcome,
			RuntimeGeneration: r.generation,
			Code:              code,
		}
	}
	superseded := func() *clientport.TunnelStarted {
		return result(clientport.TunnelUnreachable, clientport.TunnelExitedEarly)
	}
	// terminal is what the client's observed end or a Stop says about the start.
	terminal := func() *clientport.TunnelStarted {
		s.mutex.Lock()
		defer s.mutex.Unlock()
		switch {
		case s.current != r:
			return superseded()
		case r.exit == nil:
			return nil
		case r.exit.Exited:
			return superseded()
		}
		return result(clientport.TunnelUnreachable, clientport.TunnelUnobserved)
	}
	// fail ends the group before a failed start is reported, keeping its code.
	// The proof of that end alone decides the outcome: with it the start is
	// unreachable, without it unknown and the run stays owned.
	fail := func(failed *clientport.TunnelStarted, grace, limit time.Duration) *clientport.TunnelStarted {
		if !s.holds(r) {
			return superseded()
		}
		s.phase(r, tunnel.Closing)
		proven := s.end(r, grace, limit)
		if !s.holds(r) {
			return superseded()
		}
		if !proven {
			failed.Outcome = clientport.TunnelUnknown
			return failed
		}
		s.forget(r)
		return failed
	}
	// stopped is the answer to one question between two steps: the client's
	// end wins over a withdrawn admission.
	stopped := func() (*clientport.TunnelStarted, error) {
		if failed := terminal(); failed != nil {
			return fail(failed, s.limits.grace, s.limits.kill), nil
		}
		if !admitted(ctx, check) {
			if s.stopEnds(ctx, r, check) {
				return superseded(), nil
			}
			return nil, errInterrupted
		}
		return nil, nil
	}
	healthFile := place.HealthURLFile(s.config.Root)
	deadline := s.system.now().Add(s.config.Readiness)
	published := false
	for !s.system.now().After(deadline) {
		if answer, err := stopped(); answer != nil || err != nil {
			return answer, err
		}
		base, err := place.ReadHealthURL(healthFile)
		if err != nil {
			return fail(result(clientport.TunnelUnreachable, clientport.TunnelStartFailed), s.limits.grace, s.limits.kill), nil
		}
		if answer, err := stopped(); answer != nil || err != nil {
			return answer, err
		}
		published = published || base != ""
		if left := deadline.Sub(s.system.now()); base != "" && left > 0 {
			// The request has only the readiness time that is left. Its end is
			// ours, not the caller's: ctx stays alive.
			probe, cancel := context.WithTimeout(ctx, left)
			ready := s.system.ready(probe, base+"/readyz")
			cancel()
			if answer, err := stopped(); answer != nil || err != nil {
				return answer, err
			}
			// Asked again: a late answer publishes nothing.
			if ready && !s.system.now().After(deadline) && s.publish(r, base) {
				started := result(clientport.TunnelReady, "")
				started.HealthURL = base
				return started, nil
			}
		}
		remaining := deadline.Sub(s.system.now())
		if remaining <= 0 {
			break
		}
		<-s.system.after(min(s.limits.poll, remaining))
		if answer, err := stopped(); answer != nil || err != nil {
			return answer, err
		}
	}
	if !s.holds(r) {
		return superseded(), nil
	}
	if !published {
		return fail(result(clientport.TunnelUnreachable, clientport.TunnelReadinessTimeout), s.limits.startup, s.limits.startup), nil
	}
	// A client that published its health but never became ready may be at
	// work: it keeps running until Stop.
	return result(clientport.TunnelUnknown, clientport.TunnelReadinessTimeout), nil
}

// stopEnds waits out a Stop that was asked: it reports whether the run's end
// was proven. Any other refusal waits for nothing.
func (s *Client) stopEnds(ctx context.Context, r *run, check func(context.Context) error) bool {
	if ctx.Err() != nil || !errors.Is(check(ctx), clientport.ErrStopAsked) {
		return false
	}
	for ctx.Err() == nil {
		s.mutex.Lock()
		ended, unproven := s.current != r, s.unstopped
		s.mutex.Unlock()
		if ended || unproven {
			return ended
		}
		<-s.system.after(s.limits.poll)
	}
	return false
}

func (s *Client) holds(r *run) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.current == r
}

// publish makes base the endpoint of a run that is still the current one and
// whose client has not ended.
func (s *Client) publish(r *run, base string) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.current != r || r.exit != nil {
		return false
	}
	r.health, r.life.phase = base, tunnel.Active
	return true
}

func admitted(ctx context.Context, check func(context.Context) error) bool {
	return ctx.Err() == nil && (check == nil || check(ctx) == nil)
}

func validateStart(start clientport.TunnelStart) error {
	if !executable.Absolute(start.Executable.Path) {
		return errExecutableInvalid
	}
	if !digest.Valid(start.Executable.SHA256) || start.ConnectorGeneration == 0 || start.ComputerGeneration == 0 ||
		!digest.Valid(start.BuildID) || !digest.Valid(start.LaunchContractSHA256) {
		return errStartInput
	}
	return nil
}

// deriveGeneration is one digest over a nonce and the exact identity started.
func deriveGeneration(nonce string, start clientport.TunnelStart) string {
	return digest.Of([]byte(strings.Join([]string{
		nonce,
		start.Executable.SHA256,
		strconv.FormatUint(start.ConnectorGeneration, 10),
		strconv.FormatUint(start.ComputerGeneration, 10),
		start.BuildID,
		start.LaunchContractSHA256,
	}, "\x00")))
}
