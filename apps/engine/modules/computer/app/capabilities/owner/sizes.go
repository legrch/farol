package owner

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (o *Capability) Sizes() clientport.MutationDigester {
	return o.Writes.Digester
}
