package start

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// attempt is one start under way.
type attempt struct {
	s *Capability
	// ctx ends with a withdrawal; kept does not, and is what every owner is
	// asked with.
	ctx  context.Context
	kept context.Context
	// seen orders this start against the lifecycle's Stops.
	seen connector.StartRevision
	// nth is the count of the starts begun, this one included.
	nth uint64
	// from and observed are a recovery's: the closed binding, and whether what
	// it saw still stands, which decides up to the launch.
	from     *identity.Binding
	observed func() bool
	// effected says that something was sent or written, sent that the tunnel
	// client may have been started.
	effected bool
	sent     bool
	// left says that the start was withdrawn after that: its row is a halt's.
	left bool
}

// recovered says that the observation of a recovery does not forbid going on.
// Once the client is started it decides nothing: nobody stops anything when it
// expires, so the start is one like any other.
func (a *attempt) recovered() bool {
	return a.from == nil || a.sent || a.observed != nil && a.observed()
}

// alive says that neither a Quit nor the end of the pipe to the desktop overtook
// the start. It is what the tunnel owner asks while it waits for the client:
// neither a cancellation nor an expiry is in it, so that what was dispatched is
// waited for and recorded.
func (a *attempt) alive() bool {
	return !a.s.deps.Desktop.Facts().Closed && !a.s.unheard()
}

// permitted is asked right before each effect.
func (a *attempt) permitted() bool {
	return a.ctx.Err() == nil && a.alive() && a.recovered()
}

var errResourcesMoved = failure.New(failure.Refused, "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED")

func question(yes func() bool) func(context.Context) error {
	return func(context.Context) error {
		if yes() {
			return nil
		}
		return failure.New(failure.Refused, "CONNECTOR_ADMISSION_WITHDRAWN")
	}
}

// end answers code: refused while nothing was sent or written, unknown after.
// The package comment names the one record that does not count (withdrawSaved).
func (a *attempt) end(code domain.ConnectorRefusal) capabilityport.ConnectionAnswer {
	status := connector.RecordRefused
	if a.effected {
		status = connector.RecordUnknown
	}
	return answer(status, string(code))
}

func (a *attempt) unknown(code domain.ConnectorRefusal) capabilityport.ConnectionAnswer {
	a.effected = true
	return a.end(code)
}

// withdrawn ends a start that may not go on. It says nothing about the runtime:
// the Stop that withdrew it decides closure. A start that was sent is never
// told as one that may be repeated.
func (a *attempt) withdrawn() capabilityport.ConnectionAnswer {
	if a.sent {
		a.left = true
		return a.unknown(domain.ErrConnectorUnknown)
	}
	if !a.recovered() {
		return a.end(domain.ErrConnectorAuthority)
	}
	return a.end(domain.ErrConnectorStart)
}

// note marks a record that wrote, or may have.
func (a *attempt) note(recorded connector.Recorded) connector.Recorded {
	if recorded.Status != connector.RecordRefused {
		a.effected = true
	}
	return recorded
}

// failed answers a record's own refusal.
func (a *attempt) failed(recorded connector.Recorded) capabilityport.ConnectionAnswer {
	if recorded.Status != connector.RecordRefused {
		a.effected = true
	}
	return a.end(domain.ConnectorRefusal(recorded.Code))
}

// gone ends a start whose client is proven gone, with that recorded. It says so
// beside the status, which is unknown after what was written: nothing of this
// start is still open, and Connect may be pressed again.
func (a *attempt) gone(code domain.ConnectorRefusal) capabilityport.ConnectionAnswer {
	// Its session stays open over nothing: the next start ends it first.
	if binding := a.s.deps.Session.Binding(); binding != nil {
		a.s.spent = *binding
	}
	ended := a.end(code)
	ended.Gone = true
	return ended
}

// unrecorded answers a record that could not be written after an effect:
// unknown over the latest settings, whatever refused it. A code of its own stays
// only where it already reads as unknown.
func (a *attempt) unrecorded(recorded connector.Recorded) capabilityport.ConnectionAnswer {
	switch recorded.Code {
	case codeWrite, codeAppUnknown, string(domain.ErrConnectorUnknown):
		return a.unknown(domain.ConnectorRefusal(recorded.Code))
	}
	return a.unknown(domain.ErrConnectorUnknown)
}

// record saves what became of the runtime. An unknown one that cannot be saved
// is kept in this process.
func (a *attempt) record(state connector.RuntimeState, generation string, computer uint64) connector.Recorded {
	recorded := a.note(a.s.deps.Records.Record(a.kept, request.Runtime(connector.RuntimeObservation{
		State:              state,
		RuntimeGeneration:  generation,
		ComputerGeneration: computer,
		BuildID:            a.s.deps.BuildID,
	}, a.s.deps.Now())))
	if state == connector.RuntimeUnknown && recorded.Status != connector.RecordDone {
		a.s.lose()
	}
	return recorded
}

// code is the machine code of a port's failure.
func code(err error) string {
	var classified interface {
		Code() string
	}
	if errors.As(err, &classified) {
		return classified.Code()
	}
	return err.Error()
}
