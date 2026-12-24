package folder

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Drift is how a saved folder compares with the directory now at its path. It
// is an observation: folders are bound by path, so it never rebinds, refuses or
// withdraws by itself.
type Drift string

const (
	Same       Drift = "same"
	Renumbered Drift = "device-renumbered"
	Different  Drift = "different-object"
	Unmeasured Drift = "unmeasured"
)

// Classify compares the saved identity with the measured one; nil is a folder
// saved without identity, or no directory now.
func Classify(bound, measured *authority.RootIdentity) Drift {
	switch {
	case bound == nil || measured == nil:
		return Unmeasured
	case bound.Inode != measured.Inode:
		return Different
	case bound.Device != measured.Device:
		return Renumbered
	}
	return Same
}
