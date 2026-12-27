package input

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"unicode/utf8"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/pkg/profile"
)

// DecodeInstallation admits the request file of a closed update, which this very
// build has to be the target of. A failure is a *delivery.Failure whose code says
// nothing of the content. No lock, process, profile or permission can be named
// here: an unknown or repeated member refuses the whole request.
func DecodeInstallation(raw []byte, buildID string) (updater.Installation, error) {
	var zero, i updater.Installation
	invalid := delivery.Refuse(delivery.ArgumentsInvalid)
	if len(raw) == 0 || len(raw) > updater.InstallationLimit || !utf8.Valid(raw) || !safeEscapes(raw) {
		return zero, invalid
	}
	root, ok := object(raw, []string{"artifactFile", "appPath", "expected", "expectedSource", "archivePath", "manifest", "recoveryParent"}, []string{"replaceReady"})
	if !ok {
		return zero, invalid
	}
	if _, named := root["replaceReady"]; named {
		return zero, delivery.Refuse(delivery.ReplaceReadyUnsupported)
	}
	var source release.HelperBuild
	expected, ok := object(root["expected"], []string{"version", "buildVersion", "buildId", "sourceCommit", "sourceTreeDigest", "artifactSha256"}, nil)
	a := &i.Approved
	a.Channel = selection.OwnerBeta
	if !ok || !build(root["expectedSource"], &source) ||
		!texts(root, map[string]*string{"artifactFile": &i.ArtifactFile, "appPath": &i.AppPath, "archivePath": &i.ArchivePath, "recoveryParent": &i.RecoveryParent}) ||
		!texts(expected, map[string]*string{"version": &a.Version, "buildVersion": &a.BuildVersion, "buildId": &a.BuildID, "sourceCommit": &a.SourceCommit, "sourceTreeDigest": &a.SourceTreeDigest, "artifactSha256": &a.Artifact}) ||
		!profile.ValidPath(i.AppPath) || filepath.Base(i.AppPath) != verification.App || !profile.ValidPath(i.ArtifactFile) || filepath.Base(i.ArtifactFile) != verification.Artifact ||
		!profile.ValidPath(i.ArchivePath) || !profile.ValidPath(i.RecoveryParent) {
		return zero, invalid
	}
	i.Manifest = root["manifest"]
	m, ok := selection.ReadPublished(i.Manifest, signature.Pinned())
	if !ok || m.TeamID != "" {
		return zero, delivery.Refuse(delivery.ManifestInvalid)
	}
	// The admitted manifest is flat. Its already validated field set rejects
	// repeated names, including escaped spellings.
	var keys map[string]json.RawMessage
	if json.Unmarshal(i.Manifest, &keys) != nil {
		return zero, delivery.Refuse(delivery.ManifestInvalid)
	}
	if _, ok := object(i.Manifest, slices.Collect(maps.Keys(keys)), nil); !ok {
		return zero, delivery.Refuse(delivery.ManifestInvalid)
	}
	i.Source = release.Build(source)
	i.Target = release.Build{Version: a.Version, BuildID: a.BuildID, Digest: a.Artifact}
	if _, ok := selection.ReadSupervised(i.Manifest, i.Approved, signature.Pinned()); !ok || !i.Advances(buildID) {
		return zero, delivery.Refuse(delivery.IdentitiesInvalid)
	}
	return i, nil
}
