// Package probe checks a Codex executable that the owner picked or that the
// settings name, and says what it proves. It saves nothing.
package probe

import "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"

// Dependencies are a Service's ports.
type Dependencies struct{ Probe client.CodexPick }

// Service holds nothing of a check.
type Service struct{ d Dependencies }

// New is inert.
func New(d Dependencies) *Service {
	return &Service{d}
}
