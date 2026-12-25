// Package policy is the Computer desktop adapter of the saved settings: the
// commands the desktop sends for the one document Go owns, the domain rule each
// of them names, and the document as the desktop follows it.
package policy

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/pkg/ipc"
)

// errInput is a document that is not the closed shape. No rule saw it.
var errInput = errors.New("SETTINGS_POLICY_REQUEST_INVALID")

// change is one command of the closed set.
type change struct {
	Kind string `json:"kind"`
	// Now is the caller's clock, for the connector records that keep a time.
	Now   string          `json:"now"`
	Input json.RawMessage `json:"input"`
}

// run applies the one rule the command names. The connector records and the
// saved settings are two sets of rules over the same facts.
func run(read facts, command change) (any, error) {
	if rule, ok := records[command.Kind]; ok {
		return rule(read.record(), command)
	}
	if rule, ok := choices[command.Kind]; ok {
		delta, err := rule(read, command.Input)
		if err != nil {
			return nil, err
		}
		return settings.Spell(delta), nil
	}
	return nil, errInput
}

// strict decodes exactly one document with no unknown field: a field the rules
// cannot see could be lost when the answer is applied.
func strict(raw []byte, into any) error {
	if ipc.ValidateJSON(raw) != nil {
		return errInput
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(into) != nil {
		return errInput
	}
	return nil
}
