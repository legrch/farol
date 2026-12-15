package desktop

import (
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// ShapedResult turns a handler result into an ok outcome whose data matches the
// closed wire shape. An error passes through untouched and first, so an
// uncertain effect stays unknown and is never reinterpreted as a refusal; a
// value that does not match the shape is an error, not an ok outcome.
func ShapedResult(shape string, value any, err error) (*Outcome, error) {
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if wire.Validate(shape, raw) != nil {
		return nil, errors.New("desktop_result_invalid")
	}
	return &Outcome{Status: "ok", Data: raw}, nil
}
