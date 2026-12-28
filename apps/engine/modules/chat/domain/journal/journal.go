// Package journal holds the values that Chat's lifecycle journal, its
// retirement and its publications are identified by.
package journal

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/root"
)

// Scope is pinned by trusted boot, never a request-body incarnation.
// One fresh backend incarnation has exactly one owning journal writer.
type Scope struct {
	ProfileID, BackendGeneration string
}

// Root identifies the qualified physical profile root; it carries no path.
// Trusted boot pins this association before the live owner is constructed.
type Root = root.Identity
