package connector

import wire "github.com/legrch/farol/gen/desktop/v1"

// Shapes is the desktop wire's own list of forms.
type Shapes struct{}

// Valid says whether a JSON value has the named form.
func (Shapes) Valid(name string, raw []byte) bool {
	return wire.Validate(name, raw) == nil
}
