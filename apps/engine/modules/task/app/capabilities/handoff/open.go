package handoff

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Open answers what the lifetime serves the handoff with. The first call opens
// it, every call hears the same.
func (c *Capability) Open() (*capabilityport.HandoffParts, error) {
	return c.parts()
}

// build opens the lifetime and starts its reader.
func (c *Capability) build(open func(launched func()) (capabilityport.HandoffParts, error)) (*capabilityport.HandoffParts, error) {
	parts, err := open(c.Wake)
	if err := failed(err, !whole(parts)); err != nil {
		return nil, err
	}
	c.watch(&parts)
	return &parts, nil
}

// whole says that no part is missing.
func whole(p capabilityport.HandoffParts) bool {
	return p.Origin != (codex.ProfileOrigin{}) && p.Journal != nil && p.Lifetime != nil && p.Access != nil && p.Observation != nil && p.Effects != nil
}

// failed is why an opening gives a call nothing to run on, nil where it does.
func failed(err error, missing bool) error {
	switch {
	case task.Unproved(err):
		// The journal may hold the change this call repeats.
		return domain.ErrUnknown
	case err != nil || missing:
		return domain.ErrUnavailable
	}
	return nil
}
