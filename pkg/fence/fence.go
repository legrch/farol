// Package fence runs one command of the Go engine on Linux inside a fence the
// kernel enforces: Landlock for files, seccomp for sockets and the calls
// Landlock does not cover, and a supervisor that ends the whole process tree.
//
// There is no unfenced mode and no fallback. The supervisor and the first stage
// of the command are this same binary, started by the engine as Command. The
// stage puts the fence around itself and then becomes the command, so a rule
// the kernel cannot enforce is a refusal before anything ran.
package fence

import "errors"

// Command is the hidden mode of the farol binary that runs the supervisor or
// the stage. It refuses to run for anyone but the engine's own binary.
const Command = "process-fence"

// Refusal is a start that ended before the command ran. Reason is one of the
// closed reasons below; it carries no path, argument or system message.
type Refusal struct {
	Reason string
}

func (r *Refusal) Error() string {
	return "fence: refused: " + r.Reason
}

// The reasons, spelled as the process service's native refusal reasons.
const (
	Admission  = "admission_policy"
	Confined   = "confinement_policy"
	Executable = "executable_integrity"
	Workspace  = "workspace_root_identity"
	Cwd        = "cwd_fence"
	Directory  = "directory_policy"
	Filesystem = "filesystem_policy"
	Helper     = "helper_preflight"
)

// reasons is the closed set; a stage names one by its index.
var reasons = []string{Admission, Confined, Executable, Workspace, Cwd, Directory, Filesystem, Helper}

// ErrUnknown is a start or a stop whose outcome was not observed. The command
// may have run; nothing may repeat it.
var ErrUnknown = errors.New("fence: outcome unknown")

func refuse(reason string) error {
	return &Refusal{Reason: reason}
}

// Result is what the supervisor observed of one command.
type Result struct {
	// Exited reports that the command's own exit was observed. Code is nil when
	// a signal ended it.
	Exited bool
	Code   *int
	Signal int
	// Drained reports that both output streams were read to their end.
	Drained bool
	// Clean reports that no process of the command's tree was left.
	Clean bool
	// Supervised reports a supervisor that finished its own work, which is a
	// clean tree: one that still has processes to end goes on without the engine.
	Supervised bool
	// Left reports that the command ended by itself and left processes behind,
	// which were ended with it. It is told of a clean tree only.
	Left bool
}
