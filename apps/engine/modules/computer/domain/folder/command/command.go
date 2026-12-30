// Package command owns the launch and output of a folder command.
package command

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Command fixes the input a selected launch must match. Only the producer
// chooses the physical root. The raw input is not kept with the execution: a
// restricted command may leave a filtered excerpt for Activity, a Full one none.
type Command struct {
	input process.ShellInput
	full  bool
}

func New(in process.ShellInput, full bool) (Command, bool) {
	if strings.ContainsRune(in.Command, 0) || !authority.CommandCwd(in.RelativeCwd, full) ||
		in.KeepStdinOpen && (!full || in.Stdin != "") {
		return Command{}, false
	}
	return Command{input: in, full: full}, true
}

// Scratch confines the check to its run's workspace and root.
func (c Command) Scratch(workspace string) bool {
	return c.input.WorkspaceID == workspace && c.input.RelativeCwd == "." && !c.input.Write
}

// Input classifies every Full launch as a write.
func (c Command) Input() process.ShellInput {
	in := c.input
	in.Write = in.Write || c.full
	return in
}

func (c Command) Matches(seal process.Seal) bool {
	in := c.Input()
	cwd := seal.Root
	if in.RelativeCwd != "." {
		cwd += "/" + in.RelativeCwd
	}
	return seal.Full == c.full && seal.WorkspaceID == in.WorkspaceID && seal.Write == in.Write && (c.full || seal.Cwd == cwd)
}
