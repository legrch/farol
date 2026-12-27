package input

import (
	"unicode/utf8"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/pkg/profile"
)

// DecodeClosedUpdate admits the launcher's one bounded frame. Preserve the
// actual embedded records, including whitespace. The received descriptors,
// source installation and site must still be checked by the owner.
func DecodeClosedUpdate(raw []byte, buildID string) (updater.Installation, error) {
	var zero updater.Installation
	if len(raw) == 0 || len(raw) > updater.InstallationLimit || !utf8.Valid(raw) || !safeEscapes(raw) {
		return zero, errInput
	}
	root, ok := object(raw, []string{"schema", "selection", "expectedSource", "archivePath", "manifest", "privateDirectory", "recoveryParent", "recoveryId", "profileMarkerSha256"}, nil)
	var schema string
	var source release.HelperBuild
	var i updater.Installation
	if !ok || !texts(root, map[string]*string{
		"profileMarkerSha256": &i.ProfileMarkerSHA256,
		"schema":              &schema, "recoveryId": &i.RecoveryID, "archivePath": &i.ArchivePath, "privateDirectory": &i.PrivateDirectory, "recoveryParent": &i.RecoveryParent,
	}) || schema != "farol.closed-update/1" || !updater.ID(i.RecoveryID) || !build(root["expectedSource"], &source) {
		return zero, errInput
	}
	if !profile.ValidPath(i.ArchivePath) || !profile.ValidPath(i.PrivateDirectory) || !profile.ValidPath(i.RecoveryParent) ||
		i.PrivateDirectory == i.RecoveryParent || i.ArchivePath == i.PrivateDirectory || i.ArchivePath == i.RecoveryParent {
		return zero, errInput
	}
	p, err := DecodePackageSelection(root["selection"], root["manifest"], buildID)
	if err != nil {
		return zero, errInput
	}
	i.Source = release.Build{Version: source.Version, BuildID: source.BuildID, Digest: source.Digest}
	i.Target = release.Build{Version: p.Approved.Version, BuildID: p.Approved.BuildID, Digest: p.Approved.Artifact}
	if !i.Advances(buildID) {
		return zero, errInput
	}
	i.Selection = string(root["selection"])
	i.Manifest = root["manifest"]
	return i, nil
}
