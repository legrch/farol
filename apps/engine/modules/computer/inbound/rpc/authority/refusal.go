package authority

import (
	"github.com/legrch/farol/pkg/envelope"
)

// codeRepeated answers an operation ID already spent. It is no answer about what
// that operation did: the desktop reads it as unknown.
const codeRepeated = "computer_authority_repeated"

// refusal passes every failure on: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	return nil, err
}
