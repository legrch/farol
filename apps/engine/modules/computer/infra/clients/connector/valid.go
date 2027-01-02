package connector

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

import wire "github.com/legrch/farol/gen/desktop/v1"

// Shapes is the desktop wire's own list of forms.
type Shapes struct{}

// Valid says whether a JSON value has the named form.
func (Shapes) Valid(params clientport.ValidParams) bool {
	name := params.Name
	raw := params.Raw

	return wire.Validate(name, raw) == nil
}
