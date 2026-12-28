// Package launch decodes what the trusted launcher selects of Task beside a start:
// the one Codex read, and what the owner turned on beside it.
package launch

import (
	"errors"

	"github.com/legrch/farol/pkg/profile"
)

var errLaunchInvalid = errors.New("CODEX_READ_LAUNCH_INVALID")

// Flag is one trusted launcher flag. Counting every occurrence
// distinguishes absence from empty and refuses last-value-wins input.
type Flag struct {
	Value string
	Count int
}

func (f *Flag) String() string { return f.Value }
func (f *Flag) Set(value string) error {
	f.Value = value
	f.Count++
	return nil
}

// Read is the launcher's optional selected Codex read: the host slot and
// the exact trusted temp parent.
type Read struct {
	HostID      string
	TrustedTemp string
	// Handoff is what the owner turned on beside the read.
	Handoff HandoffRights
}

// HandoffRights are the rights of the task handoff. Nothing decodes them: no
// flag and no desktop setting sets them yet, so every launch has them off.
type HandoffRights struct{ See, Control bool }

func (r Read) Valid() bool { return r.HostID == "codex" && profile.ValidPath(r.TrustedTemp) }

// Decode takes the two flags as one optional pair, each given exactly once to a
// native backend. Values alone do not qualify the native host, schema,
// account or provider.
func Decode(host, temp Flag, native bool) (*Read, error) {
	if host.Count == 0 && temp.Count == 0 {
		return nil, nil
	}
	selected := Read{HostID: host.Value, TrustedTemp: temp.Value}
	if !native || host.Count != 1 || temp.Count != 1 || !selected.Valid() {
		return nil, errLaunchInvalid
	}
	return &selected, nil
}

// Compose composes the launcher's selected read. A launch that selected none
// composes nothing.
func (r *Read) Compose(compose func(Read)) {
	if r != nil {
		compose(*r)
	}
}
