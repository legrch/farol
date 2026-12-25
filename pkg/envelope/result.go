package envelope

import (
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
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

// codedFailure is a module failure type that classifies itself and carries a
// stable machine code. A module type satisfies it additively; the code method
// is not called Code because the type's own field of that name may block it.
type codedFailure interface {
	error
	Kind() failure.Kind
	FailureCode() string
}

// describedFailure is a coded failure whose module shows the caller more than
// its code. The data is the module's, already in the shape of its wire.
type describedFailure interface {
	codedFailure
	FailureData() json.RawMessage
}

// Result turns a handler result into an ok outcome, and a classified failure
// into the refused or unavailable outcome that its kind and code allow. An
// uncertain effect is never reported as a refusal: a failure whose whole graph
// is not cleanly Refused or Unavailable, or whose first coded node disagrees
// with that classification or has no code, passes through untouched so the
// server reports it as unknown.
func Result(value any, err error) (*Outcome, error) {
	if err == nil {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return &Outcome{Status: "ok", Data: raw}, nil
	}
	kind := failure.Of(err)
	var status string
	switch kind {
	case failure.Refused:
		status = "refused"
	case failure.Unavailable:
		status = "unavailable"
	default:
		return nil, err
	}
	code, own, data, ok := firstCode(err)
	if !ok || own != kind || code == "" {
		return nil, err
	}
	return &Outcome{Status: status, Code: code, Data: data}, nil
}

// firstCode returns the code, kind and data of the first coded node of err in
// depth-first order. errors.As cannot find the first of two node shapes, and
// a classified node without a code must not hide a coded one behind it. The
// caller has already classified err with failure.Of as Refused or Unavailable,
// which bounds the graph and rules out a cycle, so the walk ends.
func firstCode(err error) (code string, kind failure.Kind, data json.RawMessage, ok bool) {
	switch node := err.(type) {
	case nil:
		return "", failure.Unknown, nil, false
	case *failure.Error:
		return node.Code(), node.Kind(), nil, true
	case describedFailure:
		return node.FailureCode(), node.Kind(), node.FailureData(), true
	case codedFailure:
		return node.FailureCode(), node.Kind(), nil, true
	case interface{ Unwrap() []error }:
		for _, cause := range node.Unwrap() {
			if code, kind, data, ok := firstCode(cause); ok {
				return code, kind, data, true
			}
		}
	case interface{ Unwrap() error }:
		return firstCode(node.Unwrap())
	}
	return "", failure.Unknown, nil, false
}
