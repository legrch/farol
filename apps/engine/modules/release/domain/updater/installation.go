package updater

import (
	"regexp"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Installation describes one explicitly selected update. No input carries
// an admission, an Engine observation or the right to choose a profile.
type Installation struct {
	Source, Target                                release.Build
	ArchivePath, PrivateDirectory, RecoveryParent string
	Selection, RecoveryID                         string
	// ProfileMarkerSHA256 records the launcher's observation for the owner to verify.
	ProfileMarkerSHA256 string
	Manifest            []byte
}

const InstallationLimit = 65536

var installationDigest = regexp.MustCompile("^[0-9a-f]{64}$")

// Advances checks the external baseline before any access to the profile.
// The physical owner still measures the installed release and compares its
// build number, channel, identity and tree against the complete selection.
func (i Installation) Advances(buildID string) bool {
	s, t := i.Source, i.Target
	if !selection.OwnerBeta.Holds(s.Version) || !selection.OwnerBeta.Holds(t.Version) || t.BuildID != buildID || t.BuildID == s.BuildID || t.Digest == s.Digest {
		return false
	}
	for _, value := range []string{s.Digest, s.BuildID, t.Digest, t.BuildID, i.ProfileMarkerSHA256} {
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
