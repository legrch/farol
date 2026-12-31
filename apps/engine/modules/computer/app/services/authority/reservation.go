package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Holder is what holds the reservation: a change of the authority or a
// connector start. When two interleave exactly one proceeds, so that neither
// starts carrying the authority the other is about to replace.
type Holder string

const (
	authorityChange Holder = "authority-change"
	connectorStart  Holder = "connector-start"
)

// Held names who holds the reservation that was asked for and, for a change,
// its command.
type Held struct {
	HeldBy  Holder
	Running admission.Command
}

func (s *Service) taken() bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.current != 0
}

// try takes the reservation where it is free.
func (s *Service) try(holder Holder, command admission.Command) (func(), Held) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.current != 0 {
		return nil, Held{HeldBy: s.holder, Running: s.running}
	}
	s.holds++
	token := s.holds
	s.current, s.holder, s.running = token, holder, command
	// The release of this hold alone: it clears no other.
	return func() {
		s.mu.lock()
		defer s.mu.unlock()
		if s.current != token {
			return
		}
		s.current, s.holder, s.running = 0, "", ""
	}, Held{}
}

// Reservation is the owner of the authority as the connector key change asks
// for it, a connector start, and a folder command whose caller holds nothing.
// Composition sets it before the core serves; without an owner everything is
// refused: it is held for others, and no hold of it stands.
type Reservation struct{ Authority *Service }

var (
	_ capability.KeyReservation    = Reservation{}
	_ capability.StartReservation  = Reservation{}
	_ capability.ChangeReservation = Reservation{}
)

// ReserveKeyChange takes the reservation and the connector's slot for a change of the
// connector key. An unfinished original stop refuses it, and so does a desktop
// that quits.
func (r Reservation) ReserveKeyChange(ctx context.Context) (func(), connector.Recorded) {
	s := r.Authority
	if s == nil {
		return nil, connector.Recorded{Status: connector.RecordRefused, Code: codeTransition}
	}
	ctx = context.WithoutCancel(ctx)
	release, _ := s.try(authorityChange, admission.Configure)
	if release == nil {
		return nil, recorded(s.refused(ctx, codeTransition))
	}
	// Until the reservation is granted, every way out gives it back, a panic of
	// a port included.
	granted := false
	defer func() {
		if !granted {
			release()
		}
	}()
	if s.deps.Desktop.Facts().Closed {
		return nil, recorded(s.refused(ctx, codeTransition))
	}
	free, claimed := s.deps.Slot.Claim()
	if !claimed {
		return nil, recorded(s.refused(ctx, codeRunning))
	}
	defer func() {
		if !granted {
			free()
		}
	}()
	switch ledger, err := s.deps.Stops.Status(ctx); {
	case ledger.Pending():
		// The reservation is held here, so no change is under way that would
		// finish it. Also where the journal cannot be read, by what it last knew.
		return nil, recorded(s.refused(ctx, codeStopUnfinished))
	case err != nil:
		return nil, recorded(s.refused(ctx, codeTransition))
	}
	both := func() {
		defer release()
		free()
	}
	reserved := recorded(s.answer(ctx, Done, ""))
	granted = true
	return both, reserved
}

func recorded(result Outcome) connector.Recorded {
	return connector.Recorded{Status: result.Status, Code: result.Code, Document: result.Document}
}

// HoldSettled takes the reservation and the connector's slot, as a change of
// the key does, and answers no document. False where a change, a start, an
// unfinished original stop, a Quit holds them.
func (r Reservation) HoldSettled(ctx context.Context) (func(), bool) {
	release, _ := r.ReserveKeyChange(ctx)
	return release, release != nil
}

// HoldPublication takes the reservation for the current approval.
// A connector's core serves only
// the publication it began with, so while one starts or runs the publication is
// refused, before anything is withdrawn. Neither a closed desktop nor an
// unfinished original stop is asked about: a new host publishes before the
// desktop said what it knows, and the settings owner answers for the stop.
func (r Reservation) HoldPublication(ctx context.Context) (func(), string) {
	s := r.Authority
	if s == nil {
		return nil, codeTransition
	}
	ctx = context.WithoutCancel(ctx)
	release, held := s.try(authorityChange, "")
	// Until the reservation is granted, every way out gives it back, a panic of
	// a port included.
	granted := false
	defer func() {
		if release != nil && !granted {
			release()
		}
	}()
	switch state := s.deps.Starts.State(); {
	// Asked under the reservation, where no start can begin any more. A start that
	// saves a key first runs under the reservation of that change.
	case held.HeldBy == connectorStart || state.Starting || state.Running:
		return nil, s.refused(ctx, admission.ConnectorStop).Code
	case release == nil:
		return nil, s.refused(ctx, codeTransition).Code
	}
	answer := s.answer(ctx, Done, "")
	granted = true
	return release, answer.Code
}

// hold also protects the end of a start after Quit. Callers admitting new work check the desktop.
func (r Reservation) hold(holder Holder) (func(), Held) {
	if r.Authority == nil || (holder != authorityChange && holder != connectorStart) {
		return nil, Held{}
	}
	return r.Authority.try(holder, "")
}

// HoldChange takes the reservation for one change that its own owner makes and
// stops nothing. False where another holds it.
func (r Reservation) HoldChange(context.Context) (func(), bool) {
	release, _ := r.hold(authorityChange)
	return release, release != nil
}

// HoldStart takes the reservation for a connector start.
func (r Reservation) HoldStart(context.Context) (func(), bool) {
	release, _ := r.hold(connectorStart)
	return release, release != nil
}

// Held reports that somebody holds it now; an owner that cannot say is held.
func (r Reservation) Held(ctx context.Context) bool {
	if r.Authority == nil {
		return true
	}
	result, err := r.Authority.Taken(ctx, TakenQuery{})
	return err != nil || result.Taken
}

// Stands reports that a hold is known to stand; an owner that cannot say proves
// none.
func (r Reservation) Stands(ctx context.Context) bool {
	if r.Authority == nil {
		return false
	}
	result, err := r.Authority.Taken(ctx, TakenQuery{})
	return err == nil && result.Taken
}
