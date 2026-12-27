package input

import (
	"encoding/hex"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/pkg/profile"
)

// PackageSelection is the trusted launcher's observation, separate from the
// requested update. These names must still match both inherited descriptors.
type PackageSelection struct {
	AppPath, ArtifactFile, MetadataSHA256 string
	AppIdentity, ArtifactIdentity         release.HelperIdentity
	Approved                              selection.Running
}

const MaxPackageSelection = 32768

// DecodePackageSelection binds the six independently selected fields to the
// published manifest and this build. No route, lease, executable, permission
// or profile may be supplied by this record.
func DecodePackageSelection(raw, manifest []byte, buildID string) (PackageSelection, error) {
	var p PackageSelection
	if len(raw) == 0 || len(raw) > MaxPackageSelection || int64(len(manifest)) > selection.SourceAsset.Ceiling() || !utf8.Valid(raw) || !safeEscapes(raw) {
		return p, errInput
	}
	root, ok := object(raw, []string{"schema", "appPath", "appIdentity", "artifactFile", "artifactIdentity", "metadataSha256", "expected"}, nil)
	var schema string
	if !ok || !texts(root, map[string]*string{"schema": &schema, "appPath": &p.AppPath, "artifactFile": &p.ArtifactFile, "metadataSha256": &p.MetadataSHA256}) ||
		schema != "farol.closed-package/1" || !identity(root["appIdentity"], &p.AppIdentity) || !identity(root["artifactIdentity"], &p.ArtifactIdentity) ||
		!physical(p.AppIdentity) || !physical(p.ArtifactIdentity) || p.AppIdentity == p.ArtifactIdentity ||
		!profile.ValidPath(p.AppPath) || filepath.Base(p.AppPath) != verification.App || !profile.ValidPath(p.ArtifactFile) || filepath.Base(p.ArtifactFile) != verification.Artifact ||
		len(p.MetadataSHA256) != 64 || strings.ToLower(p.MetadataSHA256) != p.MetadataSHA256 {
		return PackageSelection{}, errInput
	}
	if _, err := hex.DecodeString(p.MetadataSHA256); err != nil {
		return PackageSelection{}, errInput
	}
	expected, ok := object(root["expected"], []string{"version", "buildVersion", "buildId", "sourceCommit", "sourceTreeDigest", "artifactSha256"}, nil)
	a := &p.Approved
	a.Channel = selection.OwnerBeta
	if !ok || !texts(expected, map[string]*string{"version": &a.Version, "buildVersion": &a.BuildVersion, "buildId": &a.BuildID, "sourceCommit": &a.SourceCommit, "sourceTreeDigest": &a.SourceTreeDigest, "artifactSha256": &a.Artifact}) || a.BuildID != buildID {
		return PackageSelection{}, errInput
	}
	m, ok := selection.ReadSupervised(manifest, p.Approved, signature.Pinned())
	if !ok || m.TeamID != "" {
		return PackageSelection{}, errInput
	}
	// The admitted manifest is flat. Use its already validated field set
	// to reject repeated names, including escaped spellings, on this input.
	var keys map[string]json.RawMessage
	if json.Unmarshal(manifest, &keys) != nil {
		return PackageSelection{}, errInput
	}
	if _, ok := object(manifest, slices.Collect(maps.Keys(keys)), nil); !ok {
		return PackageSelection{}, errInput
	}
	return p, nil
}

func physical(id release.HelperIdentity) bool {
	for _, value := range []string{id.Device, id.Inode} {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != value {
			return false
		}
	}
	return true
}
