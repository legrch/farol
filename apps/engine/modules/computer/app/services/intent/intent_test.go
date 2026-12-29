package intent

import "github.com/legrch/farol/apps/engine/modules/computer/domain/intent"

// Binding is the preview's Chat identity.
func (p Preview) Binding() intent.Binding { return p.c.binding }

// Promoted is the retained turn, nil before a promotion.
func (p Preview) Promoted() *intent.Handle { return p.c.promoted }
