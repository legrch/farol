// Package reservation owns the one reservation of the Computer's authority: a
// change of the authority, a connector key change, a publication and a connector
// start each take it, and each excludes the others.
//
// One reservation admits one holder at a time and is only ever tried, never
// waited for: a second is refused at once. It is the first of the locks around a
// change: the reservation, then the connector's slot, then what the change takes
// under them (app/capabilities/authority). mu guards the holder alone and is
// held across no call. Because nothing waits for the reservation, an owner that
// asks for it under a lock of its own cannot deadlock; the connector key owner
// asks for it before its gate.
package reservation

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The codes of the answers, as the desktop has always spelled them.
const (
	codeTransition = "AUTHORITY_CHANGE_IN_PROGRESS"
	codeRunning    = "CONNECTOR_ALREADY_RUNNING"
	// An original stop that this core could not finish restricts it. Waiting
	// changes nothing: the next core is not bound by it.
	codeStopUnfinished = "AUTHORITY_STOP_UNFINISHED"
)

var (
	_ capabilityport.KeyReservation       = (*Capability)(nil)
	_ capabilityport.StartReservation     = (*Capability)(nil)
	_ capabilityport.ChangeReservation    = (*Capability)(nil)
	_ capabilityport.AuthorityReservation = (*Capability)(nil)
)

// Deps are the owners around the reservation.
type Deps struct {
	Desktop capabilityport.Admissions
	// Slot is the connector's one task, which a change of the key takes beside
	// the reservation.
	Slot  capabilityport.AuthoritySlot
	Stops capabilityport.OriginalStops
	// Starts is the owner of the connector's starts and stops. It is composed
	// after this one.
	Starts capabilityport.AuthorityStarts
	// Records hold the document that a refusal shows.
	Records capabilityport.AuthorityRecords
}

// Capability is the one owner of the reservation. A nil one is no owner, and
// everything is then refused: it is held for others, and no hold of it stands.
type Capability struct {
	deps Deps
	// mu guards the reservation: the token of the hold that has it, zero where
	// it is free, the tokens given out, and who holds it for what.
	mu      gate.Lock
	current uint64
	holds   uint64
	holder  capabilityport.Holder
	running admission.Command
}

// New composes the owner. Nothing is read or written.
func New(deps Deps) *Capability {
	return &Capability{
		deps: deps,
		mu:   gate.New(),
	}
}

func (s *Capability) taken() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current != 0
}

// try takes the reservation where it is free.
func (s *Capability) try(holder capabilityport.Holder, command admission.Command) (func(), capabilityport.Held) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != 0 {
		return nil, capabilityport.Held{
			HeldBy:  s.holder,
			Running: s.running,
		}
	}
	s.holds++
	token := s.holds
	s.current, s.holder, s.running = token, holder, command
	// The release of this hold alone: it clears no other.
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.current != token {
			return
		}
		s.current, s.holder, s.running = 0, "", ""
	}, capabilityport.Held{}
}

func (s *Capability) answer(ctx context.Context, status connector.RecordStatus, code string) connector.Recorded {
	var shown *document.Object
	if s.deps.Records != nil {
		shown = s.deps.Records.Current(ctx)
	}
	return connector.Recorded{
		Status:   status,
		Code:     code,
		Document: shown,
	}
}

func (s *Capability) refused(ctx context.Context, code string) connector.Recorded {
	return s.answer(ctx, connector.RecordRefused, code)
}
