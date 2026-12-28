// Package policy is what a change of the saved settings means: the closed set of
// kinds that a domain rule decides, each with its one rule. It is pure: a change
// is given the document and answers the next one.
package policy

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// errInput is a change that is not of the closed set. No rule saw it.
var errInput = errors.New("SETTINGS_POLICY_REQUEST_INVALID")

// change is one command of the closed set.
type change struct {
	Kind string
	// Now is the caller's clock, for the connector records that keep a time.
	Now   string
	Input json.RawMessage
}

// Known reports a kind that a rule here decides.
func Known(kind string) bool { return records[kind] != nil || choices[kind] != nil }

// Change reads one command of the closed set as a change of the settings. An
// answer that changes nothing is the given document.
func Change(kind, now string, input *document.Object) (settings.Change, error) {
	if !Known(kind) || input == nil {
		return nil, errInput
	}
	command := change{Kind: kind, Now: now, Input: document.Compact(input)}
	if halved(command.Input) {
		return nil, errInput
	}
	return func(before *document.Object) (*document.Object, error) {
		var read facts
		if strict(document.Compact(settings.Facts(before)), &read) != nil {
			return nil, errInput
		}
		answer, err := run(read, command)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(answer)
		if err != nil {
			return nil, err
		}
		value, err := document.Decode(encoded)
		if err != nil {
			return nil, err
		}
		patch, _ := value.(*document.Object)
		return settings.Patched(before, patch)
	}, nil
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

// strict decodes what a document spelled, with no unknown field: a field the
// rules cannot see could be lost when the answer is applied. A document spells a
// member once and nothing after itself, so neither is looked for here.
func strict(raw []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if halved(raw) || decoder.Decode(into) != nil {
		return errInput
	}
	return nil
}

// halved reports text with half of a surrogate pair, which a document holds and
// spells as its escape. A decoder would put another character in its place, and
// the change would save that.
func halved(raw []byte) bool {
	return bytes.Contains(bytes.ReplaceAll(raw, []byte(`\\`), nil), []byte(`\ud`))
}
