// Package command is the exact-match table of the modes of one executable.
package command

import (
	"errors"
	"fmt"
	"io"
	"slices"
)

// ErrTable is the sentinel of every command-table construction failure.
var ErrTable = errors.New("invalid command table")

// Command is one command-line mode, one-shot or long-running: the exact first argument that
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

// Defer is the command of one module constructor whose dependencies are built
// only when it runs: each run asks root for them and builds the command over
// them. The name stays the constructor's own; it is read from a command over
// zero dependencies, which is never run, so a constructor must do no more than
// capture them.
func Defer[D any](command func(D) Command, root func() D) Command {
	var none D
	return Command{Name: command(none).Name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return command(root()).Run(args, in, out, diagnostics)
	}}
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

// Run dispatches args and answers what no command owns: the usage line on
// diagnostics, nothing on stdout and exit 2.
func (t Table) Run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer, usage string) int {
	if code, ok := t.Dispatch(args, in, out, diagnostics); ok {
		return code
	}
	fmt.Fprintln(diagnostics, usage)
	return 2
}
