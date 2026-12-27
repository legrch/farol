// Package archive owns the metadata policy shared by closed preservation
// inspection and maintenance. It performs no recovery or effects.
package archive

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Capability selects archive metadata without native effects or recovery authority.
type Capability struct{}

// The role the preservation service asks of the capability.
var _ capability.ArchivePolicy = (*Capability)(nil)

// New returns the capability.
func New() *Capability { return &Capability{} }
