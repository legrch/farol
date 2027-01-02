package connector

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
)

// Audit binds the scalar filter chosen for this backend. A nil filter keeps
// audit text unavailable on every projection.
func Audit(filter output.Filter) clientport.TextMask {
	if filter == nil {
		return nil
	}
	return auditor{filter: filter}
}

type auditor struct {
	filter output.Filter
}

func (a auditor) Mask(text string) (string, error) {
	return a.filter(text)
}
