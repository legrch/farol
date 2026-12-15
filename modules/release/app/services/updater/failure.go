package updater

import "github.com/legrch/farol/modules/release/app/port"

// fail wraps causes in the updater's one outer failure (port.UpdaterFail).
func fail(uncertain bool, causes ...error) error { return port.UpdaterFail(uncertain, causes...) }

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
func (p *panicked) Unwrap() error { e, _ := p.value.(error); return e }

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
