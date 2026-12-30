// Package launch decodes what the trusted launcher selects of Task beside a start:
// the Codex host slot and its connector methods.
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
	// Handoff selects methods. Each call needs the live participant grant.
	Handoff HandoffRights
	// A journal launch does not offer a separate provider history route.
	JournalOnly bool
}

// HandoffRights select connector methods. Create alone adds no other controls.
type HandoffRights struct{ See, Create, Control bool }

// Starts selects the measurements needed to qualify a start.
func (r HandoffRights) Starts() bool { return r.See && (r.Create || r.Control) }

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
	selected.Handoff = HandoffRights{See: true, Create: true}
	selected.JournalOnly = true
	return &selected, nil
}

// OfferTurn composes the separate selected-turn tool only for a host that
// explicitly included provider history in its composition.
func (r Read) OfferTurn(offer func(string)) {
	if !r.JournalOnly {
		offer(r.HostID)
	}
}

// Compose composes the launcher's selected read. A launch that selected none
// composes nothing.
func (r *Read) Compose(compose func(Read)) {
	if r != nil {
		compose(*r)
	}
}
