package connector

import (
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
)

// Disclosure is a slot's wire verification state as the session service
// hands it back. It encodes as exactly that state.
type Disclosure struct {
	state *wire.ComputerConnectorVerificationState
}

// Disclose is the disclosure of state.
func Disclose(state *wire.ComputerConnectorVerificationState) Disclosure {
	return Disclosure{state: state}
}

// Observed sets the check ID an observation echoes on the state.
func (d Disclosure) Observed(checkID *string) port.VerificationDisclosure {
	d.state.CheckId = checkID
	return d
}

// MarshalJSON encodes the wire state.
func (d Disclosure) MarshalJSON() ([]byte, error) { return json.Marshal(d.state) }
