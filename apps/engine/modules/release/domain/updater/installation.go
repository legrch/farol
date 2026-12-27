package updater

import (
	"regexp"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Installation is one explicitly selected update. It names files and builds only:
// the home, the profile, the slot and the state of any lock are measured.
type Installation struct {
	Source, Target              release.Build
	AppPath, ArtifactFile       string
	ArchivePath, RecoveryParent string
	Approved                    selection.Running
	Manifest                    []byte
}

const (
	// InstallationLimit bounds the request file.
	InstallationLimit = 32768
	// PairPrefix and the recovery ID name the saved pair in the recovery parent.
	PairPrefix = "farol-closed-pair-"
)

// Stage is how far a closed update came, for whoever watches it. No stage is a
// result, and nothing waits for its reader.
type Stage string

const (
	// Prepared: all was checked and nothing asked to quit or written yet.
	Prepared Stage = "prepared"
	// Quitting: the desktop is about to get its only Quit.
	Quitting Stage = "quitting"
	// Installing: the profile is closed and claimed.
	Installing Stage = "installing"
)

var installationDigest = regexp.MustCompile("^[0-9a-f]{64}$")

// Advances checks the external baseline before any access to the profile.
// The physical owner still measures the installed release and compares its
// build number, channel, identity and tree against the complete selection.
func (i Installation) Advances(buildID string) bool {
	s, t := i.Source, i.Target
	if !selection.OwnerBeta.Holds(s.Version) || !selection.OwnerBeta.Holds(t.Version) || t.BuildID != buildID || t.BuildID == s.BuildID || t.Digest == s.Digest {
		return false
	}
	for _, value := range []string{s.Digest, s.BuildID, t.Digest, t.BuildID} {
		if !installationDigest.MatchString(value) {
			return false
		}
	}
	order, ok := selection.Compare(t.Version, s.Version)
	return ok && order > 0
}

// Matches is the last check on a result returned by the owning service.
// A different operation or missing helper identity cannot confirm this call.
func (i Installation) Matches(op release.Operation, helper release.HelperSelfIdentity) bool {
	return ID(op.ID) && op.Source == i.Source && op.Target == i.Target && helper.PID > 1 && helper.ProcessStart != ""
}
