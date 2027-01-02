package command

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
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
		c.d.Ledger.With(func(held repoport.LedgerHeld[*Attempt]) {
			held.State().Frozen = true
			if held.State().Retired == nil {
				held.State().Retired = c.retirement()
			}
			err = held.State().Retired
		})
		return err
	}
	var retired error
	clients := [...]identity.Client{identity.ChatGPT, identity.ClaudeLocal}
	var batches [len(clients)]drainBatch
	c.d.Ledger.With(func(held repoport.LedgerHeld[*Attempt]) {
		if retired = held.State().Retired; retired != nil {
			return
		}
		held.State().Draining = true
		for i, owner := range clients {
			batches[i] = collectDrain(held, owner)
		}
	})
	if retired != nil {
		return retired
	}
	if !c.awaitDrain(ctx, batches[:]) {
		return fence()
	}
	fenced := false
	c.d.Ledger.With(func(held repoport.LedgerHeld[*Attempt]) {
		for _, owner := range clients {
			if !verifyDrain(held, owner) {
				fenced = true
			}
		}
	})
	if fenced {
		return fence()
	}
	return nil
}

// awaitDrain runs outside the gate. Each pending start owns its late child
// until Run has stopped it and handed it to the collector.
func (c *call) awaitDrain(ctx context.Context, batches []drainBatch) bool {
	for _, batch := range batches {
		for _, end := range batch.preparing {
			end()
		}
	}
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	// A blocked acknowledgement must not prevent stopping the other jobs.
	var pending []<-chan struct{}
	fenced := false
	for _, batch := range batches {
		pending = append(pending, batch.pending...)
		fenced = fenced || batch.unknown
		for _, p := range batch.live {
			done := make(chan struct{})
			pending = append(pending, done)
			go func() {
				defer close(done)
				c.stopForDrain(ctx, p)
			}()
		}
	}
	if fenced {
		return false
	}
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			return false
		}
	}
	return ctx.Err() == nil
}

type drainBatch struct {
	preparing []context.CancelFunc
	live      []*Attempt
	pending   []<-chan struct{}
	unknown   bool
}

// collectDrain closes this client's admission and takes its work under the
// ledger gate. Cancellation and waiting both happen after releasing the gate.
func collectDrain(held repoport.LedgerHeld[*Attempt], owner identity.Client) drainBatch {
	switch owner {
	case identity.ChatGPT:
		held.State().DrainingChatGPT = true
	case identity.ClaudeLocal:
		held.State().DrainingClaudeLocal = true
	}
	var batch drainBatch
	for id, p := range held.Attempts() {
		if !p.Client().Valid() {
			batch.unknown = true
			continue
		}
		if p.Client() != owner {
			continue
		}
		// Run stops any child returned after the pending call ends.
		if p.endStart != nil {
			batch.preparing = append(batch.preparing, p.endStart)
		} else if held.Entry(id).Phase == ledger.Unsettled && p.service != nil && p.execution.Result == nil {
			batch.live = append(batch.live, p)
		}
		if p.inputDone != nil {
			batch.pending = append(batch.pending, p.inputDone)
		}
		if p.collectionDone == nil {
			batch.unknown = true
			continue
		}
		batch.pending = append(batch.pending, p.collectionDone)
	}
	return batch
}

// verifyDrain reads the retained evidence under the gate after collection.
func verifyDrain(held repoport.LedgerHeld[*Attempt], owner identity.Client) bool {
	for id, p := range held.Attempts() {
		if !p.Client().Valid() {
			return false
		}
		if p.Client() != owner {
			continue
		}
		entry := held.Entry(id)
		if entry.Phase != ledger.Settled || entry.Process == nil || entry.Process.Busy || entry.Process.Unknown {
			return false
		}
	}
	return true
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
		var service capabilityport.Process
		c.d.Ledger.With(func(repoport.LedgerHeld[*Attempt]) {
			switch {
			case p.cancelling:
				wait = p.cancelDone
			case p.service != nil && !p.stopRequested && !p.cancelUnknown && !p.capturing && !p.execution.Attempted:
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
		c.d.Ledger.With(func(repoport.LedgerHeld[*Attempt]) {
			p.cancelUnknown = err != nil || !acknowledged(out)
			p.stopRequested = p.stopRequested || !p.cancelUnknown
			p.cancelling = false
			close(p.cancelDone)
		})
		return
	}
}
