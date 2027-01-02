package process

import (
	"context"
	"errors"
	"os"
	"syscall"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func (c *Child) stop(timeout bool) {
	if settled := c.requestStop(timeout); settled != nil {
		<-settled // Automatic stops share the original result, outside the mutex.
	}
}

// requestStop retains the single original Kill independently of root Wait and
// any cancellation caller's context. A pending request is not an acknowledgement.
func (c *Child) requestStop(timeout bool) <-chan struct{} {
	c.mutex.Lock()
	if c.signalAttempted {
		settled := c.signalDone
		c.mutex.Unlock()
		return settled
	}
	if c.waited && !c.finished {
		settled := c.done
		c.mutex.Unlock()
		return settled // Observe the original waiter; an exited root needs no stop.
	}
	if c.finished {
		c.mutex.Unlock()
		return nil
	}
	c.signalAttempted = true
	c.signalDone = make(chan struct{})
	settled := c.signalDone
	c.cancelRequested = true
	c.timedOut = timeout
	root := c.process
	c.mutex.Unlock()
	// Only the retained owning resource: direct process handle or scoped anchor
	// control link. No integer identity, group scan,
	// escalation, alternate signal or executor after a refusal/unknown result.
	go func() {
		err := root.Kill()
		c.mutex.Lock()
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			// Retained OS owner reports no signal effect after reap. Keep the
			// one-shot result and let the existing waiter publish exit/cleanup.
			c.signalTerminal = true
		} else if err != nil {
			c.markStopUnknown()
		}
		c.signalCompleted = true
		close(settled)
		c.mutex.Unlock()
	}()
	return settled
}

// markStopUnknown requires the mutex. No later successful Kill or Wait can clear
// a failed control result or a cancellation caller's lost acknowledgement.
func (c *Child) markStopUnknown() {
	c.signalUnknown = true
	c.group, c.descendants = process.CleanupUnverified, process.CleanupUnverified
	if c.supervisor != "" {
		c.supervisor = process.SupervisorUnknown
	}
}
func (c *Child) Cancel(ctx context.Context) (*clientport.CancelReceipt, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, &domain.NativeFailure{}
	}
	if settled := c.requestStop(false); settled != nil {
		select {
		case <-settled:
		case <-ctx.Done():
		}
	}
	c.mutex.Lock()
	// Kill can learn that OS Wait won before Child.wait acquired this mutex.
	// Joining done cannot deadlock the waiter's independent signalDone join.
	if c.signalTerminal && !c.finished {
		done := c.done
		c.mutex.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		c.mutex.Lock()
	}
	defer c.mutex.Unlock()
	if ctx.Err() != nil {
		if c.signalAttempted && !c.signalTerminal {
			c.markStopUnknown()
		}
		return nil, &domain.NativeFailure{Unknown: true}
	}
	status := process.CancelStatusRequested
	if c.finished && c.waited && (!c.signalAttempted || c.signalTerminal) && !c.signalUnknown {
		// The retained Wait already reaped this root. There is no control effect
		// to attempt or lose; descendant cleanup remains independently observed.
		status = process.CancelStatusAlreadyTerminal
	} else if c.signalTerminal || !c.signalAttempted || !c.signalCompleted || c.signalUnknown {
		status = process.CancelStatusUnknown
	}
	return &clientport.CancelReceipt{
		Handle: c.handle,
		Status: status,
	}, nil
}
