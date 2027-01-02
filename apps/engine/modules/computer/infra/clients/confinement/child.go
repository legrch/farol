package confinement

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/pkg/fence"
)

const checkPeriod = 100 * time.Millisecond

type fencedProcess interface {
	Wait() (fence.Result, error)
	Kill() error
}

// child is the one retained command. Its answers are those of the pinned Child
// of infra/clients/process: one stop request whose result is shared and never repeated,
// and an outcome that is unknown stays unknown.
type child struct {
	handle  string
	scratch string
	// remove checks the directory selected for this command.
	remove func(string) error
	// done closes when the command has ended and every fact is final.
	done chan struct{}

	mutex   sync.Mutex
	process fencedProcess
	// stopping is the one stop request; it closes when that request answered.
	stopping         chan struct{}
	stopEnded        bool
	stopUnknown      bool
	finished         bool
	waited           bool
	drained          bool
	outputLimit      bool
	cancelRequested  bool
	timedOut         bool
	authorityLost    bool
	endedLeftRunning bool
	supervisor       process.SupervisorState
	root             process.RootState
	group            process.Cleanup
	descendants      process.Cleanup
	code             *int
	signal           int
	stdout           []byte
	stderr           []byte
}

var _ clientport.Child = (*child)(nil)

func newChild(handle, scratch string) *child {
	return &child{
		handle:      handle,
		scratch:     scratch,
		done:        make(chan struct{}),
		supervisor:  process.SupervisorRunning,
		root:        process.RootRunning,
		group:       process.CleanupPending,
		descendants: process.CleanupPending,
	}
}

func (c *child) Handle() string { return c.handle }

// own takes the started command with its deadline, its lifetime and the check
// of the current authority.
func (c *child) own(running fencedProcess, lifetime context.Context, now clock.Clock, request clientport.Spawn) {
	c.mutex.Lock()
	c.process = running
	limited := c.outputLimit
	c.mutex.Unlock()
	go c.wait()
	go func() {
		deadline := time.NewTimer(request.Deadline.Sub(now.Now()))
		defer deadline.Stop()
		select {
		case <-c.done:
		case <-lifetime.Done():
			c.stop(false)
		case <-deadline.C:
			c.stop(true)
		}
	}()
	go c.watch(lifetime, now, request)
	if limited {
		go c.stop(false)
	}
}

// watch ends the command when its authority does. A check that takes long does
// not hold the deadline.
func (c *child) watch(lifetime context.Context, now clock.Clock, request clientport.Spawn) {
	tick := time.NewTicker(checkPeriod)
	defer tick.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-tick.C:
		}
		c.mutex.Lock()
		over := c.waited || c.finished || c.stopping != nil
		c.mutex.Unlock()
		if over {
			return
		}
		if request.Check(lifetime) != nil {
			c.mutex.Lock()
			// A command that ended by itself meanwhile lost nothing.
			c.authorityLost = !c.waited && !c.finished && !c.stopEnded
			c.mutex.Unlock()
			// The check can see the expiry before the timer runs.
			c.stop(!now.Now().Before(request.Deadline))
			return
		}
	}
}

func (c *child) stop(timeout bool) {
	if answered := c.request(timeout); answered != nil {
		<-answered
	}
}

// request sends the one stop. It answers nil when the end is told, and the end
// itself when the command has ended and nothing is left to stop.
func (c *child) request(timeout bool) <-chan struct{} {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.stopping != nil {
		return c.stopping
	}
	if c.finished {
		return nil
	}
	if c.waited {
		return c.done
	}
	c.stopping = make(chan struct{})
	c.cancelRequested, c.timedOut = true, timeout
	answered, running := c.stopping, c.process
	go func() {
		err := running.Kill()
		c.mutex.Lock()
		defer c.mutex.Unlock()
		if errors.Is(err, os.ErrProcessDone) {
			// The command had ended by itself, so nothing ended it.
			c.stopEnded, c.cancelRequested, c.timedOut, c.authorityLost = true, false, false, false
		} else if err != nil {
			c.markUnknown()
		}
		close(answered)
	}()
	return answered
}

// markUnknown needs the mutex. Nothing later clears a lost stop.
func (c *child) markUnknown() {
	c.stopUnknown = true
	c.group, c.descendants = process.CleanupUnverified, process.CleanupUnverified
	c.supervisor = process.SupervisorUnknown
}

func (c *child) wait() {
	result, err := c.process.Wait()
	if err != nil {
		result = fence.Result{}
	}
	c.mutex.Lock()
	if result.Exited {
		c.root, c.waited, c.drained, c.signal = process.RootExited, true, result.Drained, result.Signal
		// Nothing is pending of an ended command: its cleanup is not proven until
		// the end below is told, which can take as long as a removal.
		c.group, c.descendants = process.CleanupUnverified, process.CleanupUnverified
		if result.Code != nil {
			code := *result.Code
			c.code = &code
		}
	}
	c.mutex.Unlock()
	removed := result.Clean && (c.scratch == "" || c.remove(c.scratch) == nil)
	c.mutex.Lock()
	// The end is told only after the stop has answered.
	if answered := c.stopping; answered != nil {
		c.mutex.Unlock()
		<-answered
		c.mutex.Lock()
	}
	defer c.mutex.Unlock()
	c.group, c.descendants = process.CleanupUnverified, process.CleanupUnverified
	// A supervisor ends with its tree. One that still has processes to end has
	// not exited, however well the command's own end is known.
	if result.Exited && result.Drained && result.Supervised && result.Clean && !c.stopUnknown {
		c.supervisor = process.SupervisorExited
		if removed {
			c.group = process.CleanupConfirmed
		}
		c.endedLeftRunning = result.Left
	} else {
		c.supervisor = process.SupervisorUnknown
	}
	c.finished = true
	close(c.done)
}

// WaitForCompletion observes the end; it proves no clean result.
func (c *child) WaitForCompletion(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return &domain.NativeFailure{}
	}
	select {
	case <-ctx.Done():
	case <-c.done:
	}
	return ctx.Err()
}

func (c *child) Read(ctx context.Context, request process.Window) (*process.Observation, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, &domain.NativeFailure{}
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	stdout, ok := window(c.stdout, request.StdoutOffset)
	if !ok {
		return nil, &domain.NativeFailure{}
	}
	stderr, ok := window(c.stderr, request.StderrOffset)
	if !ok {
		return nil, &domain.NativeFailure{}
	}
	var code *int
	if c.code != nil {
		value := *c.code
		code = &value
	}
	return &process.Observation{
		Supervisor:         c.supervisor,
		Handle:             c.handle,
		Root:               c.root,
		Waited:             c.waited,
		ExitCode:           code,
		ExitSignal:         c.signal,
		GroupCleanup:       c.group,
		DescendantCleanup:  c.descendants,
		Stdout:             stdout,
		Stderr:             stderr,
		StdoutOffset:       request.StdoutOffset,
		StderrOffset:       request.StderrOffset,
		StdoutNext:         request.StdoutOffset + uint64(len(stdout)),
		StderrNext:         request.StderrOffset + uint64(len(stderr)),
		StdoutBytes:        uint64(len(c.stdout)),
		StderrBytes:        uint64(len(c.stderr)),
		OutputLimitReached: c.outputLimit,
		OutputDrained:      c.drained,
		CancelRequested:    c.cancelRequested,
		TimedOut:           c.timedOut,
		AuthorityLost:      c.authorityLost,
		EndedLeftRunning:   c.endedLeftRunning,
	}, nil
}

func window(data []byte, offset uint64) ([]byte, bool) {
	if offset > uint64(len(data)) {
		return nil, false
	}
	end := min(offset+process.WindowBytes, uint64(len(data)))
	return append([]byte(nil), data[offset:end]...), true
}

func (c *child) Cancel(ctx context.Context) (*clientport.CancelReceipt, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, &domain.NativeFailure{}
	}
	if answered := c.request(false); answered != nil {
		select {
		case <-answered:
		case <-ctx.Done():
		}
	}
	c.mutex.Lock()
	if c.stopEnded && !c.finished {
		// The end won the race; its facts follow at once.
		c.mutex.Unlock()
		select {
		case <-c.done:
		case <-ctx.Done():
		}
		c.mutex.Lock()
	}
	defer c.mutex.Unlock()
	if ctx.Err() != nil {
		if c.stopping != nil && !c.stopEnded {
			c.markUnknown()
		}
		return nil, unknown()
	}
	status := process.CancelStatusRequested
	if c.finished && c.waited && (c.stopping == nil || c.stopEnded) && !c.stopUnknown {
		status = process.CancelStatusAlreadyTerminal
	} else if c.stopEnded || c.stopping == nil || c.stopUnknown {
		status = process.CancelStatusUnknown
	}
	return &clientport.CancelReceipt{
		Handle: c.handle,
		Status: status,
	}, nil
}

type output struct {
	child  *child
	stderr bool
}

// Write keeps the first bytes up to the bound and always drains; the command
// that reaches the bound is stopped.
func (w output) Write(data []byte) (int, error) {
	c := w.child
	c.mutex.Lock()
	count := min(len(data), process.MaximumOutput-len(c.stdout)-len(c.stderr))
	if count < len(data) {
		c.outputLimit = true
	}
	if w.stderr {
		c.stderr = append(c.stderr, data[:count]...)
	} else {
		c.stdout = append(c.stdout, data[:count]...)
	}
	stop := c.outputLimit && c.process != nil
	c.mutex.Unlock()
	if stop {
		c.stop(false)
	}
	return len(data), nil
}
