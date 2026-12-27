package capability

import "context"

// ShellHistory preserves the shell markers of the execution fence at a fresh
// start, and says whether a shell command was ever interrupted.
type ShellHistory interface {
	Preserve(context.Context) (bool, error)
}

// ExecutionDrain is the original execution fence and retired work check
// borrowed for an update while every MCP member stays excluded.
type ExecutionDrain interface {
	Check(context.Context) error
	Close() error
}
