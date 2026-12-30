package process

import processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"

// TerminalResult is the owning service's complete bounded execution result.
// The value and its rules live in the domain, which the repository that stores
// it shares.
type TerminalResult = processdomain.Completion
