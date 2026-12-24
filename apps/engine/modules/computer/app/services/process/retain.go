package process

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// RetainCommand is the lifecycle owner's one publication step for the
// original attempt. Capture retains the SAME started engine; a READ request
// never selects it.
type RetainCommand struct {
	OperationID string
	Attempt     *Attempt
	Capture     func(context.Context) (*TerminalResult, error)
}

// RetainResult is the acknowledged publication digest.
type RetainResult struct{ Digest string }

// Retain captures and publishes the original attempt's terminal result once.
// Publication has no current-connector dependency and grants no disclosure.
// Reconnect still needs a fresh admitted READ and physical checks.
func (c *Connector) Retain(ctx context.Context, cmd RetainCommand) (*RetainResult, error) {
	if !c.ready() || c.d.Publisher == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	operation, original := cmd.OperationID, cmd.Attempt
	for {
		var err error
		var done <-chan struct{}
		waiting := false
		// One transition waits an in-flight cancel ACK and claims capture.
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			current, _ := held.Attempt(operation)
			switch {
			case original != nil && current == original && original.cancelling:
				waiting, done = true, original.cancelDone
			case held.State().Frozen || original == nil || current != original || held.Entry(operation).Phase == ledger.Pending ||
				original.cancelUnknown || original.collectionErr != nil || !original.HasService() || cmd.Capture == nil:
				err = refuse("PROCESS_UNAVAILABLE")
			case original.capturing || original.publishAttempted:
				err = refuse("PROCESS_RESULT_ATTEMPT_CONSUMED")
			default:
				original.capturing = true
			}
		})
		if err != nil {
			return nil, err
		}
		if !waiting {
			break
		}
		if done == nil {
			return nil, uncertain()
		}
		select {
		case <-done:
		case <-ctx.Done():
			return nil, uncertain()
		}
	}
	result, err := cmd.Capture(ctx)
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		current, _ := held.Attempt(operation)
		switch {
		case err != nil:
			original.capturing = false
		case result == nil:
			original.capturing = false
			err = uncertain()
		case held.State().Frozen || ctx.Err() != nil || current != original ||
			original.cancelling || original.cancelUnknown || original.collectionErr != nil ||
			!ValidTerminalResult(*result) || result.Scope != original.origin || result.Intent.OperationID != operation:
			original.capturing = false
			err = uncertain()
		default:
			copy := result.Clone()
			original.result, original.publishAttempted = &copy, true
			original.publicationDone = make(chan struct{})
		}
	})
	if err != nil {
		return nil, err
	}
	// Publication is outside current-owner/app/ledger gates. The retained copy
	// survives any late error, but visible stored bytes cannot settle a lost ACK.
	digest, err := c.d.Publisher.PublishProcessTerminal(ctx, result.Clone())
	decoded, decodeErr := hex.DecodeString(digest)
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		defer close(original.publicationDone)
		original.capturing = false
		current, _ := held.Attempt(operation)
		if err != nil || ctx.Err() != nil || decodeErr != nil || len(decoded) != 32 || strings.ToLower(digest) != digest ||
			held.State().Frozen || current != original || original.cancelling || original.cancelUnknown || original.collectionErr != nil {
			err = uncertain()
			if current == original {
				held.Fail(operation, err)
			}
			return
		}
		original.publication = digest
		held.Settle(operation, result.Observation.GroupCleanup == CleanupConfirmed)
	})
	if err != nil {
		return nil, err
	}
	if c.d.Outputs != nil {
		go c.release(original, operation, digest, *result)
	}
	return &RetainResult{Digest: digest}, nil
}

// collect is the one waiter of the original attempt. It waits the SAME
// child's existing completion notification, not a PID, a new command or
// another Wait. The backend lifetime survives a request timeout and connector
// replacement. No external READ, authority renewal, polling or automatic
// cancellation occurs.
func (c *Connector) collect(p *Attempt, service *Service, operation string) {
	var err error
	defer c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		current, _ := held.Attempt(operation)
		if err != nil && (current != p || held.Entry(operation).Phase != ledger.Settled) {
			p.collectionErr = uncertain()
			if current == p {
				held.Fail(operation, p.collectionErr)
			}
		}
		close(p.collectionDone)
	})
	// The engine is passed in: a publication by another owner releases it.
	if _, err = service.WaitForCompletion(c.d.Lifetime, WaitForCompletionCommand{}); err != nil {
		return
	}
	// Claiming capture waits an original in-flight cancel ACK under the same
	// ledger transition; there is no gap in which a new cancel can slip past it.
	_, err = c.Retain(c.d.Lifetime, RetainCommand{OperationID: operation, Attempt: p, Capture: service.capture})
}

// capture is CaptureOwnedTerminal behind RetainCommand's Capture port. A
// refusal returns no result.
func (s *Service) capture(ctx context.Context) (*TerminalResult, error) {
	out, err := s.CaptureOwnedTerminal(ctx, CaptureOwnedTerminalCommand{})
	if err != nil {
		return nil, err
	}
	return &out.Terminal, nil
}
