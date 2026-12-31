// Package probe checks a Codex executable that the owner picked or that the
// settings name, and says what it proves. It saves nothing.
package probe

import "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"

// Deps are a Service's ports.
type Deps struct{ Probe client.CodexPick }

// Service holds nothing of a check.
type Service struct{ d Deps }

// New is inert.
func New(d Deps) *Service {
	return &Service{d}
}
