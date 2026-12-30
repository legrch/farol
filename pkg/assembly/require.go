package assembly

import "fmt"

// Part names a required owner. The caller checks concrete values before
// passing them through interfaces, which can hide nil pointers.
type Part struct {
	Name     string
	Present  bool
	Optional bool
}

// Require stops construction at the first missing owner in declaration order.
func Require(parts ...Part) error {
	for _, part := range parts {
		if !part.Optional && !part.Present {
			return fmt.Errorf("the engine requires %s at startup", part.Name)
		}
	}
	return nil
}

// Optional supplies the zero wiring of a missing owner. A present owner keeps
// its identity, including any components installed after construction.
func Optional[T any](owner *T) *T {
	if owner == nil {
		return new(T)
	}
	return owner
}
