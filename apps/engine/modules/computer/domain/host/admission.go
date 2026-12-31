// Package host holds the values that only the desktop knows and their pure
// rules: the snapshot it pushes, what it names of the running app, the kinds of
// the tasks and edits it enters, and the facts read of them.
package host

import "github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

// Kind is what one entry is, as the desktop names its own reservations.
type Kind string

const (
	ChatTask  Kind = "chatgpt-task"
	CodexTask Kind = "codex-host-task"
	Edit      Kind = "workspace-mutation"
)

// Admission is what became of one entry.
type Admission string

const (
	// Recorded: the task or edit is under way until it is left.
	Recorded Admission = "entered"
	// Busy: a quiet drain holds tasks and edits off; nothing was
	// entered.
	Busy Admission = "busy"
	// Closed: nothing is admitted; nothing was entered.
	Closed Admission = "closed"
	// Conflict: the operation is entered as another kind; nothing changed.
	Conflict Admission = "conflict"
)

// Facts is the desktop's admissions at one moment.
type Facts struct {
	// Closed: Quit has closed admission. Configuring: a configuration request is
	// being served.
	Closed, Configuring bool
	// Editing and Task: a workspace edit, or a ChatGPT or Codex host task, is
	// entered. Fresh: this session never owned a tunnel an earlier run left.
	Editing, Task, Fresh bool
	// Told is what the desktop named of the running app, not checked: whoever
	// runs something of it asks Resources.
	Told *Resources
}

// Careful is the answer to every question until the first push.
func Careful() Facts {
	return Facts{Closed: true, Configuring: true, Editing: true, Task: true}
}

// Shipped is the tunnel client the app carries, nil where the desktop named none.
func (f Facts) Shipped() *tunnel.Executable {
	if told := f.Told; told != nil {
		return told.Client
	}
	return nil
}

// Runtime is the runtime a folder check records, empty for an offline one.
func (f Facts) Runtime() string {
	if told := f.Told; told != nil {
		return told.Runtime
	}
	return ""
}

// Directories are what the tunnel client is given as HOME and TMPDIR; false
// until the desktop named both.
func (f Facts) Directories() (home, temp string, ok bool) {
	told := f.Told
	if told == nil || told.Home == "" || told.Temp == "" {
		return "", "", false
	}
	return told.Home, told.Temp, true
}
