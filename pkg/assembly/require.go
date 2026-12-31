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
