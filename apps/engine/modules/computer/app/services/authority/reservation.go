package authority

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// Holder is what holds the reservation: a change of the authority or a
// connector start. When two interleave exactly one proceeds, so that neither
// starts carrying the authority the other is about to replace.
type Holder string

const (
	AuthorityChange Holder = "authority-change"
	ConnectorStart  Holder = "connector-start"
)

// Held names who holds the reservation that was asked for and, for a change,
// its command.
type Held struct {
	HeldBy  Holder
	Running admission.Command
}

// HoldCommand asks for the reservation.
type HoldCommand struct{ Holder Holder }

// HoldResult carries the release of a reservation that was free; Release is nil
// where it was held, and Held says by whom.
type HoldResult struct {
	Release func()
	Held
}

// ErrHolder refuses a hold for neither of the two holders.
var ErrHolder = errors.New("no such holder of the authority")

// Hold takes the reservation without waiting for it. It does not refuse over a
// closed desktop: an update that a Quit applies is held after that Quit, and a
// start's end is recorded after it. Whoever admits new work under a hold asks
// the desktop itself.
func (s *Service) Hold(_ context.Context, command HoldCommand) (*HoldResult, error) {
	switch command.Holder {
	case AuthorityChange, ConnectorStart:
	default:
		return &HoldResult{}, ErrHolder
	}
	release, held := s.try(command.Holder, "")
	return &HoldResult{Release: release, Held: held}, nil
}

// TakenQuery asks whether the reservation is held, and takes nothing.
type TakenQuery struct{}

// TakenResult says whether somebody holds it now.
type TakenResult struct{ Taken bool }

// Taken answers without waiting for the reservation.
func (s *Service) Taken(context.Context, TakenQuery) (*TakenResult, error) {
	return &TakenResult{Taken: s.taken()}, nil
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

// ReserveKeyChange takes the reservation and the connector's slot.
func (r Reservation) ReserveKeyChange(ctx context.Context) (func(), connector.Recorded) {
	refused := connector.Recorded{Status: connector.RecordRefused, Code: codeTransition}
	if r.Authority == nil {
		return nil, refused
	}
	result, err := r.Authority.Reserve(ctx, ReserveCommand{})
	if err != nil {
		// Nothing was asked of the key or the settings.
		return nil, refused
	}
	return result.Release, connector.Recorded{Status: result.Status, Code: result.Code, Document: result.Document}
}

// HoldSettled takes the reservation and the connector's slot, as a change of
// the key does, and answers no document. False where a change, a start, an
// unfinished original stop, a Quit or an update holds them.
func (r Reservation) HoldSettled(ctx context.Context) (func(), bool) {
	release, _ := r.ReserveKeyChange(ctx)
	return release, release != nil
}

// HoldPublication takes the reservation for a publication the desktop asked for,
// or answers the code of what refuses it.
func (r Reservation) HoldPublication(ctx context.Context) (func(), string) {
	if r.Authority == nil {
		return nil, codeTransition
	}
	result, err := r.Authority.ReservePublication(ctx, ReservePublicationCommand{})
	if err != nil {
		return nil, codeTransition
	}
	return result.Release, result.Code
}

// HoldChange takes the reservation for one change that its own owner makes and
// stops nothing. False where another holds it.
func (r Reservation) HoldChange(ctx context.Context) (func(), bool) {
	if r.Authority == nil {
		return nil, false
	}
	held, err := r.Authority.Hold(ctx, HoldCommand{Holder: AuthorityChange})
	if err != nil || held.Release == nil {
		return nil, false
	}
	return held.Release, true
}

// HoldStart takes the reservation for a connector start.
func (r Reservation) HoldStart(ctx context.Context) (func(), bool) {
	if r.Authority == nil {
		return nil, false
	}
	result, err := r.Authority.Hold(ctx, HoldCommand{Holder: ConnectorStart})
	if err != nil || result.Release == nil {
		return nil, false
	}
	return result.Release, true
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
