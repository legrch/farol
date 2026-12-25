package delegation

import (
	"errors"

	"github.com/legrch/farol/pkg/profile"
)

var errLaunchInvalid = errors.New("CODEX_READ_LAUNCH_INVALID")

// LaunchFlag is one trusted launcher flag. Counting every occurrence
// distinguishes absence from empty and refuses last-value-wins input.
type LaunchFlag struct {
	Value string
	Count int
}

func (f *LaunchFlag) String() string { return f.Value }
func (f *LaunchFlag) Set(value string) error {
	f.Value = value
	f.Count++
	return nil
}

// ReadLaunch is the launcher's optional selected Codex read: the host slot and
// the exact trusted temp parent.
type ReadLaunch struct {
	HostID      string
	TrustedTemp string
	// Handoff is what the owner turned on beside the read.
	Handoff HandoffRights
}

// HandoffRights are the rights of the task handoff. Nothing decodes them: no
// flag and no desktop setting sets them yet, so every launch has them off.
type HandoffRights struct{ See, Control bool }

func (r ReadLaunch) Valid() bool { return r.HostID == "codex" && profile.ValidPath(r.TrustedTemp) }

// DecodeReadLaunch takes the two flags as one optional pair, each given exactly
// once to a native backend. Values alone do not qualify the native host, schema,
// account or provider.
func DecodeReadLaunch(host, temp LaunchFlag, native bool) (*ReadLaunch, error) {
	if host.Count == 0 && temp.Count == 0 {
		return nil, nil
	}
	selected := ReadLaunch{HostID: host.Value, TrustedTemp: temp.Value}
	if !native || host.Count != 1 || temp.Count != 1 || !selected.Valid() {
		return nil, errLaunchInvalid
	}
	return &selected, nil
}

// Compose composes the launcher's selected read. A launch that selected none
// composes nothing.
func (r *ReadLaunch) Compose(compose func(ReadLaunch)) {
	if r != nil {
		compose(*r)
	}
}
