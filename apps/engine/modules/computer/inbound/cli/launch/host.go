package launch

import (
	"context"
	"errors"
	"slices"
)

var (
	errRuntimeUnavailable = errors.New("native_runtime_unavailable")
	errMethodConflict     = errors.New("native_method_conflict")
)

// Application is the native application of one trusted launch: the method set
// it serves and the release of everything it owns.
type Application[M any] interface {
	Methods() (M, error)
	Close() error
}

// Host serves what one launch composes. A serve without a trusted launch has no
// native application and serve receives the zero method set. Otherwise the
// application is opened under ctx, serve receives its methods, and it is closed
// on every exit after it opened, its close failure joined to the answer.
func Host[R Read, S, M any, A Application[M]](ctx context.Context, launch *Launch[R, S], generation string, open func(context.Context, Launch[R, S], string) (A, error), serve func(M) error) (result error) {
	var none M
	if launch == nil {
		return serve(none)
	}
	application, err := open(ctx, *launch, generation)
	if err != nil {
		code := refusalCode(err)
		if code == "PROFILE_IN_USE" && launch.Fresh() {
			code = "FRESH_SESSION_CLAIM_BUSY"
		}
		return &openingFailure{
			cause: err,
			code:  code,
		}
	}
	defer func() { result = errors.Join(result, application.Close()) }()
	methods, err := application.Methods()
	if err != nil {
		return Unconfirmed(err)
	}
	return serve(methods)
}

// Offer is the method set of an application that can serve. An absent, closed
// or partly composed one offers nothing and is not asked for its methods.
func Offer[A, M any](application *A, ready func(*A) bool, methods func(*A) (M, error)) (M, error) {
	var none M
	if application == nil || !ready(application) {
		return none, errRuntimeUnavailable
	}
	return methods(application)
}

// Ready allows an open host to offer its methods only with its live entries.
func Ready(closed bool, entries ...bool) bool {
	return !closed && !slices.Contains(entries, false)
}

// Merge is the one method set of several, as merge joins them. Sets that merge
// refuses, which is where two name one method, offer nothing.
func Merge[M any](merge func(...M) (M, error), sets ...M) (M, error) {
	merged, err := merge(sets...)
	if err != nil {
		var none M
		return none, errMethodConflict
	}
	return merged, nil
}
