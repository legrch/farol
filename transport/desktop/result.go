package desktop

import (
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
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
	code, own, ok := firstCode(err)
	if !ok || own != kind || code == "" {
		return nil, err
	}
	return &Outcome{Status: status, Code: code}, nil
}

// firstCode returns the code and kind of the first coded node of err in
// depth-first order. errors.As cannot find the first of two node shapes, and
// a classified node without a code must not hide a coded one behind it. The
// caller has already classified err with failure.Of as Refused or Unavailable,
// which bounds the graph and rules out a cycle, so the walk ends.
func firstCode(err error) (code string, kind failure.Kind, ok bool) {
	switch node := err.(type) {
	case nil:
		return "", failure.Unknown, false
	case *failure.Error:
		return node.Code(), node.Kind(), true
	case codedFailure:
		return node.FailureCode(), node.Kind(), true
	case interface{ Unwrap() []error }:
		for _, cause := range node.Unwrap() {
			if code, kind, ok := firstCode(cause); ok {
				return code, kind, true
			}
		}
	case interface{ Unwrap() error }:
		return firstCode(node.Unwrap())
	}
	return "", failure.Unknown, false
}
