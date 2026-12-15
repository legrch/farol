package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
)

// ErrTable is the sentinel of every command-table construction failure.
var ErrTable = errors.New("invalid command table")

// Command is one one-shot command-line mode: the exact first argument that
// selects it and the entry that runs it. Run receives the arguments after the
// name, the caller's own standard streams and the diagnostics writer, and
// returns the process exit code. The signature is the one boot.Run hands on, so
// an entry that needs closable or *os.File streams still receives them
// unwrapped; an entry with another signature is registered through a plain
// forwarding function.
type Command struct {
	Name string
	Run  func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int
}

// Table is an immutable set of commands selected by an exact first argument.
// Its zero value matches nothing.
type Table struct {
	commands []Command
}

// NewTable registers commands in the given order. It refuses an empty or
// duplicate name and a command without an entry, with an error wrapping
// ErrTable, and then returns the zero Table.
func NewTable(commands ...Command) (Table, error) {
	seen := make(map[string]struct{}, len(commands))
	for _, command := range commands {
		if command.Name == "" {
			return Table{}, fmt.Errorf("%w: empty command name", ErrTable)
		}
		if command.Run == nil {
			return Table{}, fmt.Errorf("%w: command %q has no entry", ErrTable, command.Name)
		}
		if _, duplicate := seen[command.Name]; duplicate {
			return Table{}, fmt.Errorf("%w: duplicate command %q", ErrTable, command.Name)
		}
		seen[command.Name] = struct{}{}
	}
	return Table{commands: slices.Clone(commands)}, nil
}

// Names lists the registered names in registration order.
func (t Table) Names() []string {
	names := make([]string, len(t.commands))
	for i, command := range t.commands {
		names[i] = command.Name
	}
	return names
}

// Dispatch runs the command whose name equals args[0] exactly and reports true
// with its exit code, unchanged. The command receives args[1:] itself, not a
// copy, and the caller's stream values as they are. With no arguments or no
// match nothing runs and the result is (0, false). The table adds no deadline,
// logging or recovery: each command owns its own.
func (t Table) Dispatch(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	for _, command := range t.commands {
		if command.Name == args[0] {
			return command.Run(args[1:], in, out, diagnostics), true
		}
	}
	return 0, false
}
