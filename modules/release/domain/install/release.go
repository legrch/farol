package install

import (
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

// Manifest is the verified release manifest of the staged bundle. Raw keeps
// the exact file bytes for the custody record.
type Manifest struct {
	Schema, Repository, Version, BuildVersion, Platform, Arch, ArtifactSha256, BuildID string
	Raw                                                                                json.RawMessage
}

// ParseManifest admits only a stable darwin/arm64 release manifest of this
// repository. It keeps an independent copy of data.
func ParseManifest(data []byte) (Manifest, error) {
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
	}
	if json.Unmarshal(data, &raw) != nil || raw.Schema != "farol.github-release/1" || raw.Repository != "legrch/farol" || raw.Platform != "darwin" || raw.Arch != "arm64" || raw.Channel != "stable" || len(raw.ArtifactSha256) != 64 || len(raw.BuildID) != 64 || !StableVersion(raw.Version) || !BuildVersion(raw.BuildVersion) {
		return m, New(ManifestInvalid)
	}
	for _, h := range []string{raw.ArtifactSha256, raw.BuildID} {
		if _, e := hex.DecodeString(h); e != nil || h != strings.ToLower(h) {
			return m, New(ManifestInvalid)
		}
	}
	m = Manifest{raw.Schema, raw.Repository, raw.Version, raw.BuildVersion, raw.Platform, raw.Arch, raw.ArtifactSha256, raw.BuildID, append(json.RawMessage(nil), data...)}
	return m, nil
}

// Values is the complete manifest check that runs just before the intent
// record: every field of a stable release, agreeing with the parsed manifest.
func Values(m Manifest) (map[string]string, bool) {
	values, valid := ManifestValues(m.Raw, false)
	if !valid || values["version"] != m.Version || values["buildVersion"] != m.BuildVersion || values["buildId"] != m.BuildID || values["artifactSha256"] != m.ArtifactSha256 {
		return values, false
	}
	return values, true
}

// ManifestValues admits a complete stable release manifest with exactly the
// published fields and returns its string fields. A retained manifest from the
// former release repository is admitted only where allowRetainedRepository.
func ManifestValues(raw []byte, allowRetainedRepository bool) (map[string]string, bool) {
	required := []string{"schema", "repository", "channel", "product", "bundleId", "version", "buildVersion", "sourceCommit", "sourceTreeDigest", "buildId", "artifactSha256", "archiveSha256", "archiveName", "archiveSize", "platform", "arch", "signing", "notarized", "sourceDirty"}
	fields, ok := object(raw, required, nil)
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
	var archiveSize int64
	if json.Unmarshal(fields["archiveSize"], &archiveSize) != nil || archiveSize < 1 || archiveSize > 2147483648 {
		return nil, false
	}
	notarized, valid := boolean(fields, "notarized")
	if !valid || notarized {
		return nil, false
	}
	sourceDirty, valid := boolean(fields, "sourceDirty")
	if !valid || sourceDirty {
		return nil, false
	}
	repository := values["repository"]
	valid = values["schema"] == "farol.github-release/1" &&
		(repository == "legrch/farol" || (allowRetainedRepository && repository == "legrch/farol-releases")) &&
		values["channel"] == "stable" && values["product"] == "Farol" &&
		values["bundleId"] == "io.github.legrch.farol" &&
		StableVersion(values["version"]) &&
		BuildVersion(values["buildVersion"]) &&
		HexString(values["sourceCommit"], 40) &&
		HexString(values["sourceTreeDigest"], 64) &&
		HexString(values["buildId"], 64) &&
		HexString(values["artifactSha256"], 64) &&
		HexString(values["archiveSha256"], 64) &&
		values["archiveName"] == "Farol-"+values["version"]+"-darwin-arm64.zip" &&
		!strings.Contains(values["archiveName"], "..") &&
		values["platform"] == "darwin" && values["arch"] == "arm64" &&
		values["signing"] == "unsigned"
	return values, valid
}

// StableVersion reports a canonical three-part decimal version.
func StableVersion(version string) bool {
	_, ok := parseVersion(version)
	return ok
}

func parseVersion(version string) ([3]uint64, bool) {
	var parts [3]uint64
	items := strings.Split(version, ".")
	if len(items) != 3 {
		return parts, false
	}
	for i, item := range items {
		value, err := strconv.ParseUint(item, 10, 64)
		if err != nil || strconv.FormatUint(value, 10) != item {
			return parts, false
		}
		parts[i] = value
	}
	return parts, true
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
	left, ok := parseVersion(a)
	right, valid := parseVersion(b)
	if !ok || !valid {
		return 0, false
	}
	for i := range left {
		if left[i] < right[i] {
			return -1, true
		}
		if left[i] > right[i] {
			return 1, true
		}
	}
	return 0, true
}

// digest reports 64 lower-case hex digits.
func digest(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
