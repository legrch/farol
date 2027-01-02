//go:build unix

package role

import (
	"context"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Probe is a context that sees which step of the composition consults it. It
// records the steps and the files that appear as a trace, and can act on, or
// end, exactly one step: a step with no file of its own to damage has a
// position in a test without a seam in the product. It works only where the
// product hands on the caller's own context.
type Probe struct {
	context.Context
	// Cancel is the step whose consultations are answered as cancelled.
	Cancel string
	// On is the step whose first consultation runs Act. An Act that waits
	// holds the product there.
	On  string
	Act func()
	// Trace is what was seen, in order.
	Trace []string

	root string
	seen map[string]bool
}

// steps names each step's trace entry and its function, by package and name,
// which a move of the composition keeps.
var steps = map[string]string{
	"fresh claim":      "apps/engine/modules/chat/infra/repos/fresh.Start",
	"handoff store":    "apps/engine/modules/chat/infra/repos/handoff.New",
	"handoff open":     "apps/engine/modules/chat/app/capabilities/handoff.(*Capability).Open",
	"journal":          "apps/engine/modules/chat/infra/repos/lifecycle.New",
	"results":          "apps/engine/modules/chat/infra/repos/result.NewNative",
	"chat lifecycle":   "apps/engine/modules/chat/app/capabilities/lifecycle.New",
	"mutation store":   "apps/engine/modules/computer/infra/repos/mutation.New",
	"mutation history": "apps/engine/modules/computer/infra/repos/mutation.(*Repo).FreshHistory",
	// Only a retirement replaces a journal; no start reaches it.
	"journal replacement": "apps/engine/modules/chat/infra/repos/lifecycle.(*disk).replace",
	"settings freeze":     "apps/engine/modules/computer/app/capabilities/settings.(*Capability).Read",
	"process drain":       "apps/engine/modules/computer/app/capabilities/command.(*Capability).DrainProcesses",
	// A retired read asks its lease again after the store answered it.
	"archive recheck": "apps/engine/modules/chat/app/services/archive.recheck",
}

// NewProbe watches the files below root. Those it already holds are left out of
// the trace.
func NewProbe(t *testing.T, root string) *Probe {
	t.Helper()
	p := &Probe{
		Context: context.Background(),
		root:    root,
		seen:    map[string]bool{},
	}
	p.Ignore(t)
	return p
}

// Ignore leaves the files that are there now out of the trace, for a test that
// damages the profile after it made the probe.
func (p *Probe) Ignore(t *testing.T) {
	t.Helper()
	must(t, filepath.WalkDir(p.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(p.root, path)
		p.seen[name] = true
		return err
	}))
}

// Done is nil, so no context derived from the probe watches it.
func (p *Probe) Done() <-chan struct{} { return nil }

func (p *Probe) Err() error {
	var counters [64]uintptr
	frames := runtime.CallersFrames(counters[:runtime.Callers(2, counters[:])])
	var stack []string
	for {
		frame, more := frames.Next()
		for step, function := range steps {
			if strings.HasSuffix(frame.Function, "/"+function) {
				stack = append(stack, step)
			}
		}
		if !more {
			break
		}
	}
	p.Look()
	cancelled := false
	for _, step := range slices.Backward(stack) {
		if !p.seen[step] {
			p.seen[step] = true
			p.Trace = append(p.Trace, step)
			if step == p.On {
				p.Act()
			}
		}
		cancelled = cancelled || step == p.Cancel
	}
	if cancelled {
		return context.Canceled
	}
	return nil
}

// Look appends the files that appeared since the last look. It runs inside the
// composition, so it reports nothing and ignores an entry that vanished.
func (p *Probe) Look() {
	var found []string
	_ = filepath.WalkDir(p.root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if name, err := filepath.Rel(p.root, path); err == nil && !p.seen[name] {
				found = append(found, stateName(name))
				p.seen[name] = true
			}
		}
		return nil
	})
	slices.Sort(found)
	p.Trace = append(p.Trace, slices.Compact(found)...)
}

// stateName hides the per-run parts of a state file's path.
func stateName(name string) string {
	parts := strings.Split(name, string(filepath.Separator))
	for i, part := range parts {
		if i < len(parts)-1 && strings.HasPrefix(part, "fresh-") {
			parts[i] = "fresh-*"
		}
		if strings.HasSuffix(part, ".tmp") {
			parts[i] = "*.tmp"
		}
	}
	return strings.Join(parts, "/")
}
