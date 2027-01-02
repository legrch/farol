package filesystem

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/change"
)

// Mutable is an independent native producer.
type Mutable struct {
	change *change.Mutable
}

// NewMutableWithFilePolicy pairs with NewWithFilePolicy at the same trusted
// composition boundary. It changes filename semantics, never the publication
// guard, expected digest, descriptor validation or native transaction protocol.
func NewMutableWithFilePolicy(trustedHome string, selected authority.FilePolicy, protectedRoots ...workspace.Root) (*Mutable, error) {
	if _, err := NewWithFilePolicy(trustedHome, selected); err != nil {
		return nil, err
	}
	work, err := change.NewMutable(trustedHome, selected, protectedRoots...)
	if err != nil {
		return nil, err
	}
	return &Mutable{change: work}, nil
}

var _ clientport.MutableWorkspace = (*Mutable)(nil)
