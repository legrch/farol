package updater

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// interrupted answers for the bare value whether it is one of the two context
// sentinels. Identity, never errors.Is: a value that only matches one is not it.
func interrupted(err error) bool {
	return err == context.Canceled || err == context.DeadlineExceeded
}

// fail wraps causes in the updater's one outer failure (updaterdomain.Fail).
func fail(uncertain bool, causes ...error) error {
	return updaterdomain.Fail(interrupted, uncertain, causes...)
}

// join is nil without a non-nil cause. A sent refused frame passes unchanged
// through custody cleanup that itself succeeded; any other cause beside it
// makes the outcome unknown.
func join(uncertain bool, causes ...error) error {
	var only error
	count := 0
	for _, e := range causes {
		if e != nil {
			only = e
			count++
		}
	}
	if count == 0 {
		return nil
	}
	if r, ok := only.(*refused); ok && r != nil && count == 1 {
		return r
	}
	return fail(uncertain, causes...)
}

type panicked struct{ value any }

func (p *panicked) Error() string { return "release_closed_helper_callback_panicked" }
func (p *panicked) Unwrap() error {
	if p == nil {
		return nil
	}
	e, _ := p.value.(error)
	return e
}

func panicOf(p any) error { return &panicked{value: p} }

// call runs fn and turns its panic into an unknown failure.
func call(fn func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fail(true, panicOf(p))
		}
	}()
	return fn()
}

type logged interface {
	UpdaterLogCode() (string, bool)
}

// logCode is the code a helper log record carries for err: the first
// execution failure's code, else the first recovery failure's code, else
// helper_failed. It never logs native errors, request data or paths. An answer
// that lies beyond the walk's budget is helper_failed.
func logCode(err error) string {
	var native *release.HelperRecoveryFailure
	var code string
	asked, answered, found := false, false, false
	complete := updaterdomain.Walk(err, func(e error) bool {
		if f, ok := e.(logged); ok && !asked {
			asked = true
			code, answered = f.UpdaterLogCode()
		}
		if f, ok := e.(*release.HelperRecoveryFailure); ok && !found {
			found, native = true, f
		}
		return !answered
	})
	switch {
	case answered:
		return code
	case complete && native != nil:
		return native.Code
	}
	return "helper_failed"
}
