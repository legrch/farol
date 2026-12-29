package folder

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

const (
	PickChosen    PickAnswer = "chosen"
	PickCancelled PickAnswer = "cancelled"
	pickInvalid   PickAnswer = "invalid"
)

// refusal is why a pick names no folder, empty when it does.
func (p *Picked) refusal() string {
	switch {
	case p != nil && p.Answer == PickCancelled:
		return rules.CodeCancelled
	case p == nil || p.Answer != PickChosen || !authority.CanonicalPath(p.Root) || !rules.Measured(p.Identity):
		return rules.CodeSelection
	}
	return ""
}
