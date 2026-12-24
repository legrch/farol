package envelope

import (
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// DecodeRead admits one read-only desktop request into value. A read carries
// no operation identity; its body is strict JSON (no duplicate keys or
// trailing values) that matches the closed wire shape before it is decoded.
// The checks run in that order, so a refused body never reaches a decoder.
func DecodeRead(request Request, shape string, value any) bool {
	if request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate(shape, request.Body) != nil {
		return false
	}
	return json.Unmarshal(request.Body, value) == nil
}

// InvalidRequest is the closed refusal of a malformed desktop request. It
// happens before any effect and is never retryable with the same body.
func InvalidRequest() (*Outcome, error) {
	return &Outcome{Status: "refused", Code: "invalid_ingress_request"}, nil
}

// DecodeBody admits one desktop request body into value. The body is strict
// JSON (no duplicate keys or trailing values) that matches the closed wire
// shape before it is decoded, so a refused body never reaches a decoder. Unlike
// DecodeRead it does not look at the operation identity; the caller owns that.
func DecodeBody(request Request, shape string, value any) error {
	if ipc.ValidateJSON(request.Body) != nil || wire.Validate(shape, request.Body) != nil {
		return errors.New("desktop_body_invalid")
	}
	return json.Unmarshal(request.Body, value)
}
