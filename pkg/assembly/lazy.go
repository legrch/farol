package assembly

// Lazy keeps one component whose construction can fail: the component, or the
// first failure. The zero value is ready. It must not be copied after the first
// Get.
type Lazy[T any] struct {
	value T
	err   error
	state state
}

// Get returns the component or its first failure, calling build only the first
// time: a failed construction is never repeated, and what it returned beside
// the error is dropped. A component that asks for itself while it is built is a
// programming error and panics with its type.
func (l *Lazy[T]) Get(build func() (T, error)) (T, error) {
	switch l.state {
	case built:
		return l.value, l.err
	case building:
		panic(cycle((*T)(nil)))
	}
	l.state = building
	value, err := build()
	l.state = built
	if err != nil {
		l.err = err
		return l.value, err
	}
	l.value = value
	return value, nil
}
