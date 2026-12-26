package install

import (
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Manifest is the verified release manifest of the staged bundle. Raw keeps
// the exact file bytes for the custody record. TeamID is empty for an unsigned
// release.
type Manifest struct {
	Schema, Repository, Version, BuildVersion, Platform, Arch, ArtifactSha256, BuildID, TeamID string
	Raw                                                                                        json.RawMessage
}

// ParseManifest admits only a stable darwin/arm64 release manifest of this
// repository, from the publisher that pin takes packages of. It keeps an
// independent copy of data.
func ParseManifest(data []byte, pin publisher.Pin) (Manifest, error) {
	var m Manifest
	var raw struct {
		Schema         string `json:"schema"`
		Repository     string `json:"repository"`
		Version        string `json:"version"`
		BuildVersion   string `json:"buildVersion"`
		Channel        string `json:"channel"`
		Platform       string `json:"platform"`
		Arch           string `json:"arch"`
		ArtifactSha256 string `json:"artifactSha256"`
		BuildID        string `json:"buildId"`
		TeamID         string `json:"teamId"`
	}
	if json.Unmarshal(data, &raw) != nil || !pin.Takes(raw.TeamID) || raw.Schema != formatOf(raw.TeamID) || raw.Repository != "legrch/farol" || raw.Platform != "darwin" || raw.Arch != "arm64" || raw.Channel != "stable" || len(raw.ArtifactSha256) != 64 || len(raw.BuildID) != 64 || !StableVersion(raw.Version) || !BuildVersion(raw.BuildVersion) {
		return m, New(ManifestInvalid)
	}
	for _, h := range []string{raw.ArtifactSha256, raw.BuildID} {
		if _, e := hex.DecodeString(h); e != nil || h != strings.ToLower(h) {
			return m, New(ManifestInvalid)
		}
	}
	m = Manifest{raw.Schema, raw.Repository, raw.Version, raw.BuildVersion, raw.Platform, raw.Arch, raw.ArtifactSha256, raw.BuildID, raw.TeamID, append(json.RawMessage(nil), data...)}
	return m, nil
}

// formatOf is the format of the manifest of a release by that team: the first
// one is always unsigned and names none.
func formatOf(team string) string {
	if team == "" {
		return "farol.github-release/1"
	}
	return "farol.github-release/2"
}

// Values is the complete manifest check that runs just before the intent
// record: every field of a stable release, agreeing with the parsed manifest.
func Values(m Manifest, pin publisher.Pin) (map[string]string, bool) {
	values, valid := ManifestValues(m.Raw, false, pin)
	if !valid || values["teamId"] != m.TeamID || values["version"] != m.Version || values["buildVersion"] != m.BuildVersion || values["buildId"] != m.BuildID || values["artifactSha256"] != m.ArtifactSha256 {
		return values, false
	}
	return values, true
}

// ManifestValues admits a complete stable release manifest with exactly the
// published fields and returns its string fields. A retained manifest from the
// former release repository is admitted only where allowRetainedRepository, a
// signed one only from the pinned team. Only a signed one has a teamId.
func ManifestValues(raw []byte, allowRetainedRepository bool, pin publisher.Pin) (map[string]string, bool) {
	required := []string{"schema", "repository", "channel", "product", "bundleId", "version", "buildVersion", "sourceCommit", "sourceTreeDigest", "buildId", "artifactSha256", "archiveSha256", "archiveName", "archiveSize", "platform", "arch", "signing", "notarized", "sourceDirty"}
	fields, ok := object(raw, required, []string{"teamId"})
	if !ok {
		return nil, false
	}
	values := make(map[string]string, len(required))
	for _, key := range required {
		if key == "archiveSize" || key == "notarized" || key == "sourceDirty" {
			continue
		}
		value, valid := text(fields, key)
		if !valid {
			return nil, false
		}
		values[key] = value
	}
	if _, signed := fields["teamId"]; signed {
		team, valid := text(fields, "teamId")
		if !valid {
			return nil, false
		}
		values["teamId"] = team
	}
	// The published manifest, narrowed to what an installation admits: a stable
	// release whose numbers the installer can hold, its size a plain integer.
	var archiveSize int64
	manifest, valid := selection.ReadManifest(raw, pin)
	valid = valid && json.Unmarshal(fields["archiveSize"], &archiveSize) == nil &&
		(manifest.Repository == "legrch/farol" || allowRetainedRepository) &&
		manifest.Channel == selection.Stable && StableVersion(manifest.Version) &&
		BuildVersion(manifest.BuildVersion)
	return values, valid
}

// StableVersion reports a canonical three-part decimal version whose parts the
// installer can hold.
func StableVersion(version string) bool {
	parsed, ok := selection.ParseVersion(version)
	if !ok || len(parsed.Prerelease) > 0 {
		return false
	}
	for _, number := range parsed.Numbers {
		if _, err := strconv.ParseUint(number, 10, 64); err != nil {
			return false
		}
	}
	return true
}

// BuildVersion reports a canonical positive decimal of at most nine digits.
func BuildVersion(value string) bool {
	if len(value) == 0 || len(value) > 9 {
		return false
	}
	n, err := strconv.ParseUint(value, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == value
}

// CompareVersion orders two stable versions; ok is false unless both are.
func CompareVersion(a, b string) (int, bool) {
	if !StableVersion(a) || !StableVersion(b) {
		return 0, false
	}
	return selection.Compare(a, b)
}

// digest reports 64 lower-case hex digits.
func digest(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
