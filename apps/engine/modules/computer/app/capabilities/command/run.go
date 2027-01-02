package command

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// started is the live attempt while it starts.
type started struct {
	c         *call
	attempt   *Attempt
	operation string
	// draining: the ledger was draining when the attempt was finished.
	draining bool
}

// finish ends the pending record with err. Before the start the attempt has no
// child: it is settled and its collection is over.
func (s *started) finish(err error, beforeStart bool) {
	c, attempt, operation := s.c, s.attempt, s.operation
	c.d.Ledger.With(func(held repoport.LedgerHeld[*Attempt]) {
		attempt.endStart = nil
		if !beforeStart && attempt.service != nil {
			attempt.handle = attempt.service.Handle()
		}
		s.draining = held.State().DrainingFor(attempt.Client())
		held.Finish(repoport.LedgerFinishParams{
			ID: operation,
			Outcome: ledger.Outcome{
				Failure: err,
				Settled: beforeStart,
			},
		})
		if beforeStart {
			close(attempt.collectionDone)
		}
	})
}

// Originate keeps the original scope on the attempt, then asks the journal for
// the reservation of exactly that scope.
func (s *started) Originate(selected process.ConnectorScope) (repoport.ProcessReservation, error) {
	if selected.Host.Client != s.attempt.Client() {
		err := refuse("PROCESS_UNAVAILABLE")
		s.finish(err, true)
		return nil, err
	}
	s.c.d.Ledger.With(func(repoport.LedgerHeld[*Attempt]) { s.attempt.execution.Origin = selected })
	reservation, err := s.c.d.Journal.ConnectorProcessReservation(selected)
	if err != nil || reservation == nil {
		err = refuse("PROCESS_UNAVAILABLE")
		s.finish(err, true)
		return nil, err
	}
	return reservation, nil
}

// Refuse finishes the attempt before the start with err.
func (s *started) Refuse(err error) {
	s.finish(err, true)
}

// Run takes the attempt's engine, makes ONE Dispatch and hands the child to its
// collector.
func (s *started) Run(ctx context.Context, run capabilityport.CommandRun) (string, error) {
	c, attempt, operation := s.c, s.attempt, s.operation
	service := run.Process
	var err error
	blocked := false
	c.d.Ledger.With(func(held repoport.LedgerHeld[*Attempt]) {
		attempt.service, attempt.workspace = service, run.Workspace
		attempt.inputOpen = attempt.full && run.KeepOpen
		if attempt.full {
			attempt.folder = run.Folder
		}
		attempt.startedAt = c.d.Clock.Now().UnixMilli()
		// Retirement or recovery may have begun during preparation.
		blocked = ledger.StartBlocked(*held.State(), attempt.Client())
	})
	if blocked {
		err = refuse("PROCESS_UNAVAILABLE")
		s.finish(err, true)
		return "", err
	}
	handle, err := service.Dispatch(ctx)
	if err != nil {
		handle, err = "", process.Refused(err)
	} else if handle == "" {
		err = uncertain()
	}
	// An operation the journal already held started nothing here. The attempt
	// has no child to collect or settle, and later reads are of the stored
	// result. The caller is still told that the outcome is not known.
	if service.Recorded() {
		c.d.Ledger.With(func(repoport.LedgerHeld[*Attempt]) {
			attempt.earlier, attempt.service, attempt.workspace = true, nil, nil
		})
		s.finish(err, true)
		return "", err
	}
	if !service.Started() && neverSpawned(err) {
		c.d.Ledger.With(func(repoport.LedgerHeld[*Attempt]) { attempt.unstarted = true })
	}
	// Once Dispatch was entered, errors can follow durable reservation or
	// dispatch. Even terminal memory observation is not a durable result
	// publication. Keep retirement fenced until the existing repository owns
	// qualified settlement.
	s.finish(err, false)
	// Drain could not select a child while dispatch was pending. Even a
	// lost start response can leave the original child in our custody.
	if s.draining && service.Started() {
		c.stopForDrain(c.d.Lifetime, attempt)
		err = uncertain()
	}
	// The original child remains owned even when final Dispatch disclosure
	// fails. Its backend-lifetime collector never renews execution or READ.
	go c.collect(attempt, service, operation)
	return handle, err
}

// neverSpawned reports that Dispatch ended with err before it asked for a child.
// An unconfirmed reservation is unknown to the journal, but nothing ran.
func neverSpawned(err error) bool {
	var failure *domain.ProcessFailure
	return errors.As(err, &failure) && (!failure.Unknown || failure.Code == "PROCESS_RESERVATION_UNKNOWN")
}
