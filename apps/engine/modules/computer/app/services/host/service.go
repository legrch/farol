// Package host is the one owner, in memory, of what only the desktop knows:
// whether it admits anything, whether a configuration request is under way,
// which tasks and edits are under way, and what a start needs of the running
// app. The desktop pushes the whole of its part with a counter, and enters and
// leaves each task and edit. The Go owners ask here instead of asking the
// desktop.
//
// Until the first push every question is answered as the careful one. All of
// it ends with this process, as the desktop's own admissions end with theirs.
//
// Lock order: mu is a leaf. It guards memory alone and is held over no port
// call, so that it may be asked under any other lock, the settings turn
// included, and never waits behind an effect.
package host

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

// Snapshot is the whole of what the desktop pushes.
type Snapshot struct {
	// Quit: Quit has closed admission. It never opens again.
	Quit bool
	// Update: an installed update has closed admission. One that is called off
	// opens it again.
	Update bool
	// Configuring: a configuration request is being served.
	Configuring bool
	// Fresh: this session never owned a tunnel an earlier run left.
	Fresh bool
	// Resources names the app's execution resources, nil where none is told.
	Resources *Resources
}

// Dependencies are the owners around the facts.
type Dependencies struct {
	// Image rechecks an app that runs from a private copy of the installed
	// image; nil where this process has no such owner, and then nothing is run
	// from one.
	Image capability.InstalledImage
	// Program is this engine's own executable, which the tunnel client runs. A
	// private copy that does not contain it is refused.
	Program string
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() { g <- struct{}{} }

func (g gate) unlock() { <-g }

// Service is the one owner of the desktop's facts.
type Service struct {
	deps Dependencies
	// mu guards the rest.
	mu gate
	// pushed: a first push was taken. counter is that of the newest one.
	pushed  bool
	counter uint64
	held    Snapshot
	// quit stays once any push said so.
	quit bool
	// entries are the tasks and edits under way, by the desktop's operation.
	entries map[string]Kind
	// quiet counts the drains and updates that hold every task and edit off.
	quiet int
	// work counts what only an update waits for, and updates the updates among
	// the quiets, which hold that off too.
	work, updates int
}

// New composes the owner. Nothing is known until the first push.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, mu: make(gate, 1), entries: map[string]Kind{}}
}
