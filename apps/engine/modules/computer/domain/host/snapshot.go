package host

import "github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

// Snapshot is the whole of what the desktop pushes.
type Snapshot struct {
	// Quit: Quit has closed admission. It never opens again.
	Quit bool
	// Configuring: a configuration request is being served.
	Configuring bool
	// Fresh: this session never owned a tunnel an earlier run left.
	Fresh bool
	// Resources names the app's execution resources, nil where none is told.
	Resources *Resources
}

// Resources is where the running app has its execution resources, and what the
// tunnel client is given.
type Resources struct {
	// Executable runs the files of Directory.
	Executable string
	Directory  string
	// Home and Temp are what the tunnel client is given as HOME and TMPDIR.
	Home string
	Temp string
	// Client is the tunnel client the app carries, nil only where a test fixture
	// chooses one.
	Client *tunnel.Executable
	// Runtime is the runtime a folder check records, empty for an offline one.
	Runtime string
}

// Clone is a copy that shares nothing with the original, nil of nil.
func (r *Resources) Clone() *Resources {
	copied := clone(r)
	if copied != nil {
		copied.Client = clone(copied.Client)
	}
	return copied
}

func clone[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
