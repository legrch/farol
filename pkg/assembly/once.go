// Package assembly keeps the components a composition root builds: each is made
// on first use and handed out again afterwards (ADR-0005). Getters run while a
// role is built, on one goroutine, so nothing here takes a lock; a component
// that is asked for by concurrent work does not belong in these types.
package assembly

import (
	"fmt"
	"strings"
)

// state is how far the one construction of a component came.
type state uint8

const (
	absent state = iota
	building
	built
)

// Once keeps one component whose construction cannot fail. The zero value is
// ready. It must not be copied after the first Get.
type Once[T any] struct {
	value T
	state state
}

// Get returns the component, calling build only the first time. A component
// that asks for itself while it is built is a programming error and panics with
// its type.
func (o *Once[T]) Get(build func() T) T {
	switch o.state {
	case built:
		return o.value
	case building:
		panic(cycle((*T)(nil)))
	}
	o.state = building
	o.value = build()
	o.state = built
	return o.value
}

// cycle names the component behind a nil pointer to its type.
func cycle(pointer any) string {
	return "assembly: a component needs itself while it is built: " + strings.TrimPrefix(fmt.Sprintf("%T", pointer), "*")
}
