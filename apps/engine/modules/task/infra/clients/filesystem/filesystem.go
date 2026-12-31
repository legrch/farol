//go:build unix

// Package filesystem reads the local files that may be a Codex. It writes and
// runs nothing.
package filesystem

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

var _ client.Executables = Executables{}

// Executables is the local filesystem.
type Executables struct{}
