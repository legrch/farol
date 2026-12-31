package process

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type Child struct {
	releaseCaches                                                                         func()
	full                                                                                  bool
	stdoutDropped, stderrDropped                                                          uint64
	supervisor                                                                            processdomain.SupervisorState
	mutex                                                                                 sync.Mutex
	handle                                                                                string
	process                                                                               owned
	root                                                                                  processdomain.RootState
	group, descendants                                                                    processdomain.Cleanup
	waited, drained, finished                                                             bool
	code                                                                                  *int
	signal                                                                                int
	stdout, stderr                                                                        []byte
	outputLimit, cancelRequested, timedOut, authorityLost, signalAttempted, signalUnknown bool
	signalCompleted, signalTerminal                                                       bool
	signalDone                                                                            chan struct{}
	deadline, watch                                                                       timer
	done                                                                                  chan struct{}
}

var _ client.Child = (*Child)(nil)
var _ client.ChildCompletion = (*Child)(nil)

func (c *Child) Handle() string { return c.handle }

// WaitForCompletion observes only the existing waiter's notification. Root
// Wait, stop settlement, output drain and cohort cleanup must still be validated
// by retention.
func (c *Child) WaitForCompletion(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return &processdomain.NativeFailure{}
	}
	if c == nil || c.done == nil {
		return &processdomain.NativeFailure{Unknown: true}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		if err := ctx.Err(); err != nil {
			return err
		}
		return nil
	}
}

func (c *Child) wait() {
	observed, err := c.process.Wait()
	c.mutex.Lock()
	if err == nil && observed.Waited {
		c.root = processdomain.RootExited
		c.waited = true
		c.drained = observed.Drained
		c.signal = observed.Signal
		if observed.Code != nil {
			code := *observed.Code
			c.code = &code
		}
	}
	// Preserve the original root facts immediately, but do not publish completion
	// or classify the supervisor until the single original control call resolves.
	// Waiting outside the mutex lets Kill, IPC fences and cancellation contexts
	// publish their independent sticky result.
	if c.signalAttempted && !c.signalCompleted && c.signalDone != nil {
		settled := c.signalDone
		c.mutex.Unlock()
		<-settled
		c.mutex.Lock()
	}
	// os.Process.Wait is EXACT root evidence only. Unsupported descendant tracking
	// remain unverified even for a clean exit 0; group cleanup needs its own witness.
	if c.supervisor != "" {
		previous := c.supervisor
		c.supervisor = processdomain.SupervisorUnknown
		stopKnown := !c.signalUnknown && (!c.signalAttempted || c.signalCompleted)
		if previous == processdomain.SupervisorRunning && err == nil && observed.supervisorExited && observed.Waited && observed.Drained && stopKnown {
			c.supervisor = processdomain.SupervisorExited
		}
	}
	c.finished = true
	c.group = processdomain.CleanupUnverified
	c.descendants = processdomain.CleanupUnverified
	if c.supervisor == processdomain.SupervisorExited && observed.groupGone && !c.signalUnknown {
		c.group = processdomain.CleanupConfirmed
	}
	deadline, watch := c.deadline, c.watch
	release := c.releaseCaches
	confirmed := c.group == processdomain.CleanupConfirmed
	c.mutex.Unlock()
	if deadline != nil {
		deadline.Stop()
	}
	if watch != nil {
		watch.Stop()
	}
	if confirmed && release != nil {
		release()
	}
	close(c.done)
}

// Each stream keeps its own tail so a busy writer cannot evict the other.
// Once full the slice is circular, with its oldest byte at dropped modulo size.
func roll(stream *[]byte, dropped *uint64, data []byte) {
	const size = processdomain.MaximumOutput / 2
	n := min(size-len(*stream), len(data))
	*stream = append(*stream, data[:n]...)
	data = data[n:]
	if len(data) > size {
		*dropped += uint64(len(data) - size)
		data = data[len(data)-size:]
	}
	if len(data) > 0 {
		start := int(*dropped % size)
		copied := copy((*stream)[start:], data)
		copy(*stream, data[copied:])
		*dropped += uint64(len(data))
	}
}

func ringWindow(data []byte, dropped, offset uint64) ([]byte, bool) {
	if dropped == 0 {
		return window(data, offset)
	}
	size := uint64(len(data))
	if offset > size {
		return nil, false
	}
	start := (dropped + offset) % size
	page := make([]byte, min(size-offset, processdomain.WindowBytes))
	n := copy(page, data[start:])
	copy(page[n:], data)
	return page, true
}

func window(data []byte, offset uint64) ([]byte, bool) {
	if offset > uint64(len(data)) {
		return nil, false
	}
	end := offset + processdomain.WindowBytes
	if end > uint64(len(data)) {
		end = uint64(len(data))
	}
	return append([]byte(nil), data[int(offset):int(end)]...), true
}
func (c *Child) Read(ctx context.Context, request client.Window) (*processdomain.Observation, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, &processdomain.NativeFailure{}
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	request.StdoutOffset = processdomain.Position(request.StdoutOffset, c.stdoutDropped, uint64(len(c.stdout)), request.Tail)
	request.StderrOffset = processdomain.Position(request.StderrOffset, c.stderrDropped, uint64(len(c.stderr)), request.Tail)
	out, ok := ringWindow(c.stdout, c.stdoutDropped, request.StdoutOffset)
	if !ok {
		return nil, &processdomain.NativeFailure{}
	}
	diagnostic, ok := ringWindow(c.stderr, c.stderrDropped, request.StderrOffset)
	if !ok {
		return nil, &processdomain.NativeFailure{}
	}
	var code *int
	if c.code != nil {
		copy := *c.code
		code = &copy
	}
	return &processdomain.Observation{Supervisor: c.supervisor, Handle: c.handle, Root: c.root, Waited: c.waited, ExitCode: code, ExitSignal: c.signal,
		GroupCleanup: c.group, DescendantCleanup: c.descendants, Stdout: out, Stderr: diagnostic,
		StdoutOffset: request.StdoutOffset, StderrOffset: request.StderrOffset,
		StdoutNext: request.StdoutOffset + uint64(len(out)), StderrNext: request.StderrOffset + uint64(len(diagnostic)),
		StdoutDropped: c.stdoutDropped, StderrDropped: c.stderrDropped, StdoutBytes: uint64(len(c.stdout)), StderrBytes: uint64(len(c.stderr)),
		OutputLimitReached: c.outputLimit, OutputDrained: c.drained, CancelRequested: c.cancelRequested, TimedOut: c.timedOut, AuthorityLost: c.authorityLost}, nil
}

type streamWriter struct {
	child  *Child
	stderr bool
}

func (w streamWriter) Write(data []byte) (int, error) {
	c := w.child
	c.mutex.Lock()
	if c.full {
		if w.stderr {
			roll(&c.stderr, &c.stderrDropped, data)
		} else {
			roll(&c.stdout, &c.stdoutDropped, data)
		}
		c.mutex.Unlock()
		return len(data), nil
	}
	available := processdomain.MaximumOutput - len(c.stdout) - len(c.stderr)
	count := len(data)
	if count > available {
		count = available
		c.outputLimit = true
	}
	if w.stderr {
		c.stderr = append(c.stderr, data[:count]...)
	} else {
		c.stdout = append(c.stdout, data[:count]...)
	}
	limited, ready := c.outputLimit, c.process != nil
	c.mutex.Unlock()
	if limited && ready {
		c.stop(false)
	}
	// Always drain; truncation/cancellation is explicit, not an IO retry.
	return len(data), nil
}
