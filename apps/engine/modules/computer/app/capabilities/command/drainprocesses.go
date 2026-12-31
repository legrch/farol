package command

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// DrainProcesses drains the connector process operations for a native
// retirement. It closes admission and requests Stop on each original child
// before waiting for collection. A Stop acknowledgement alone cannot settle the
// operation. A running or unknown execution owner or lost ACK remains a
// failed retirement, even if later disk bytes look complete. Known supervisor
// exit preserves its result but cannot settle unverified group cleanup.
// Without a ledger there is nothing to drain; an owner whose ledger cannot be
// read may still hold attempts, so it is unknown.
func (r *Capability) DrainProcesses(ctx context.Context) error {
	c, err := r.read()
	if err != nil {
		return c.retirement()
	}
	if c.d.Ledger == nil {
		return nil
	}
	fence := func() error {
		var err error
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			held.State().Frozen = true
			if held.State().Retired == nil {
				held.State().Retired = c.retirement()
			}
			err = held.State().Retired
		})
		return err
	}
	var retired error
	fenced := false
	var pending []<-chan struct{}
	var preparing []context.CancelFunc
	var live []*Attempt
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		if retired = held.State().Retired; retired != nil {
			return
		}
		held.State().Draining = true
		for id, p := range held.Attempts() {
			// Start stops any child returned after the pending call ends.
			if p.endStart != nil {
				preparing = append(preparing, p.endStart)
			} else if held.Entry(id).Phase == ledger.Unsettled && p.service != nil && p.execution.Result == nil {
				live = append(live, p)
			}
			if p.inputDone != nil {
				pending = append(pending, p.inputDone)
			}
			if p.collectionDone == nil {
				fenced = true
				continue
			}
			pending = append(pending, p.collectionDone)
		}
	})
	for _, end := range preparing {
		end()
	}
	switch {
	case retired != nil:
		return retired
	case ctx == nil || ctx.Err() != nil:
		return fence()
	}
	// A blocked acknowledgement must not prevent stopping the other jobs.
	for _, p := range live {
		done := make(chan struct{})
		pending = append(pending, done)
		go func() {
			defer close(done)
			c.stopForDrain(ctx, p)
		}()
	}
	if fenced {
		return fence()
	}
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			return fence()
		}
	}
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		for id, p := range held.Attempts() {
			if held.Entry(id).Phase != ledger.Settled || p.collectionErr != nil || p.inputDone != nil || p.inputUnknown || p.cancelling || p.cancelUnknown {
				fenced = true
				return
			}
		}
	})
	if fenced {
		return fence()
	}
	return nil
}

// retirement is the refusal a failed drain leaves on the ledger.
func (c *call) retirement() error {
	if c.d.Retirement == nil {
		return uncertain()
	}
	return c.d.Retirement()
}

// stopForDrain serializes with connector cancellation and collection. A
// concurrent cancellation may have been refused before reaching the child.
// Stop itself remembers any attempt, including a lost acknowledgement.
func (c *call) stopForDrain(ctx context.Context, p *Attempt) {
	for {
		var wait <-chan struct{}
		var service capability.Process
		c.d.Ledger.With(func(repo.LedgerHeld[*Attempt]) {
			switch {
			case p.cancelling:
				wait = p.cancelDone
			case p.service != nil && !p.cancelUnknown && !p.capturing && !p.execution.Attempted:
				service = p.service
				p.cancelling = true
				p.cancelDone = make(chan struct{})
			}
		})
		if wait != nil {
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return
			}
		}
		if service == nil {
			return
		}
		out, err := service.Stop(ctx, service.Handle())
		c.d.Ledger.With(func(repo.LedgerHeld[*Attempt]) {
			p.cancelUnknown = err != nil || out == process.CancelStatusUnknown
			p.cancelling = false
			close(p.cancelDone)
		})
		return
	}
}
