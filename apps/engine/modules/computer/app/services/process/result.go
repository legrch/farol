package process

import processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"

// TerminalResult is the owning service's complete bounded execution result.
// The value and its rules live in the domain, which the repository that stores
// it shares.
type TerminalResult = processdomain.Completion

// ValidTerminalResult is pure value validation; it grants no authority.
func ValidTerminalResult(v TerminalResult) bool { return v.Valid() }

// ResultState classifies a validated retained value without native IO/authority.
func ResultState(v TerminalResult) State { return v.State() }
