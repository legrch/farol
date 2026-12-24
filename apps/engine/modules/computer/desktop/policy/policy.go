// Package policy is the Computer desktop adapter for the rules of the saved
// settings and connector record. The desktop sends the facts of one revision
// and one change; the answer is the fields that change, or a refusal. It holds
// no state and writes nothing: the desktop owns the settings file.
package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Methods serves the one rule read. It needs no native runtime, so it may run
// concurrently.
func Methods() map[string]envelope.Method {
	return map[string]envelope.Method{"computer.settings.policy": {Concurrent: true, Handle: decide}}
}

// errInput is a document that is not the closed shape. No rule saw it.
var errInput = errors.New("SETTINGS_POLICY_REQUEST_INVALID")

// change is one command of the closed set.
type change struct {
	Kind string `json:"kind"`
	// Now is the caller's clock, for the connector records that keep a time.
	Now   string          `json:"now"`
	Input json.RawMessage `json:"input"`
}

func decide(_ context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerSettingsPolicyRequest
	if !envelope.DecodeRead(request, "ComputerSettingsPolicyRequest", &body) {
		return envelope.InvalidRequest()
	}
	var read facts
	var command change
	if strict([]byte(body.Facts), &read) != nil || strict([]byte(body.Command), &command) != nil {
		return envelope.InvalidRequest()
	}
	// The answer is stamped with the envelope's revision, so the facts it was
	// computed from must be that revision.
	if body.Revision != strconv.FormatUint(read.Revision, 10) {
		return envelope.InvalidRequest()
	}
	answer, err := run(read, command)
	var saved settings.Refusal
	var record connector.Refusal
	switch {
	case errors.As(err, &saved):
		return &envelope.Outcome{Status: "refused", Code: string(saved)}, nil
	case errors.As(err, &record):
		return &envelope.Outcome{Status: "refused", Code: string(record)}, nil
	case errors.Is(err, errInput):
		return envelope.InvalidRequest()
	case err != nil:
		return nil, err
	}
	patch, err := json.Marshal(answer)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(wire.ComputerSettingsPolicyResponse{Revision: body.Revision, Patch: string(patch)})
	if err != nil {
		return nil, err
	}
	return &envelope.Outcome{Status: "ok", Data: raw}, nil
}

// run applies the one rule the command names. The connector records and the
// saved settings are two sets of rules over the same facts.
func run(read facts, command change) (any, error) {
	// The two questions that change nothing.
	switch command.Kind {
	case "resume":
		return resume(read, command.Input)
	case "resumable":
		return resumable(read, command.Input)
	}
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
