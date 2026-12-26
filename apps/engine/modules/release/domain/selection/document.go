package selection

import (
	"regexp"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

const (
	repository = "legrch/farol"
	// Historical manifests are local recovery evidence, never a second feed.
	retiredRepository = "legrch/farol-releases"
	maxArchiveBytes   = 2_147_483_648
	// A manifest of the first format is always unsigned, one of the second always
	// signed and notarized.
	unsignedFormat = 1
	signedFormat   = 2
)

// Manifest is a release manifest whose every field was checked. TeamID is empty
// for an unsigned release.
type Manifest struct {
	Schema           string  `json:"schema"`
	Repository       string  `json:"repository"`
	Channel          Channel `json:"channel"`
	Product          string  `json:"product"`
	BundleID         string  `json:"bundleId"`
	Version          string  `json:"version"`
	BuildVersion     string  `json:"buildVersion"`
	SourceCommit     string  `json:"sourceCommit"`
	SourceTreeDigest string  `json:"sourceTreeDigest"`
	BuildID          string  `json:"buildId"`
	ArtifactSha256   string  `json:"artifactSha256"`
	ArchiveSha256    string  `json:"archiveSha256"`
	ArchiveName      string  `json:"archiveName"`
	ArchiveSize      int64   `json:"archiveSize"`
	Platform         string  `json:"platform"`
	Arch             string  `json:"arch"`
	Signing          string  `json:"signing"`
	TeamID           string  `json:"teamId,omitempty"`
	Notarized        bool    `json:"notarized"`
	SourceDirty      bool    `json:"sourceDirty"`
}

var (
	manifestKeys = []string{"schema", "repository", "channel", "product", "bundleId", "version", "buildVersion", "sourceCommit", "sourceTreeDigest", "buildId", "artifactSha256", "archiveSha256", "archiveName", "archiveSize", "platform", "arch", "signing", "notarized", "sourceDirty"}
	signedKeys   = append(slices.Clone(manifestKeys), "teamId")
	commitForm   = regexp.MustCompile(`^[a-f0-9]{40}$`)
	digestForm   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	schemaForm   = regexp.MustCompile(`^farol\.github-release/([1-9][0-9]{0,3})$`)
)

// ReadManifest admits a complete manifest of the release feed or of the retired
// repository. Only a local record may hold the second. A signed one has to be of
// the pinned team; an unsigned one stays readable as a record of the past.
func ReadManifest(data []byte, pin signature.Pin) (Manifest, bool) {
	value, ok := document.Decode(data)
	if !ok {
		return Manifest{}, false
	}
	return manifestOf(value, pin)
}

// ReadPublished applies current feed admission even when the bytes arrive locally.
func ReadPublished(data []byte, pin signature.Pin) (Manifest, bool) {
	value, ok := document.Decode(data)
	if !ok {
		return Manifest{}, false
	}
	m, reason := published(value, pin)
	return m, reason == ""
}

func manifestOf(value any, pin signature.Pin) (Manifest, bool) {
	object, ok := value.(map[string]any)
	format := formatOf(value)
	keys := manifestKeys
	if format == signedFormat {
		keys = signedKeys
	}
	if !ok || !document.Exactly(object, keys) {
		return Manifest{}, false
	}
	text := func(key string) string {
		value, _ := object[key].(string)
		return value
	}
	size, sized := document.Whole(object["archiveSize"])
	notarized, noted := object["notarized"].(bool)
	dirty, marked := object["sourceDirty"].(bool)
	m := Manifest{
		Schema: text("schema"), Repository: text("repository"), Channel: Channel(text("channel")),
		Product: text("product"), BundleID: text("bundleId"), Version: text("version"),
		BuildVersion: text("buildVersion"), SourceCommit: text("sourceCommit"),
		SourceTreeDigest: text("sourceTreeDigest"), BuildID: text("buildId"),
		ArtifactSha256: text("artifactSha256"), ArchiveSha256: text("archiveSha256"),
		ArchiveName: text("archiveName"), ArchiveSize: size, Platform: text("platform"),
		Arch: text("arch"), Signing: text("signing"), TeamID: text("teamId"), Notarized: notarized, SourceDirty: dirty,
	}
	// A version its channel holds is a version, and neither its archive's name
	// nor any other field can then carry a path. A long version makes a name no
	// asset may have.
	if !signing(format, m, pin) ||
		!slices.Contains([]string{repository, retiredRepository}, m.Repository) ||
		!m.Channel.Holds(m.Version) || m.Product != "Farol" || m.BundleID != "io.github.legrch.farol" ||
		!buildForm.MatchString(m.BuildVersion) || !commitForm.MatchString(m.SourceCommit) ||
		!digestForm.MatchString(m.SourceTreeDigest) || !digestForm.MatchString(m.BuildID) ||
		!digestForm.MatchString(m.ArtifactSha256) || !digestForm.MatchString(m.ArchiveSha256) ||
		m.ArchiveName != "Farol-"+m.Version+"-darwin-arm64.zip" || !assetName(m.ArchiveName) ||
		!sized || size < 1 || size > maxArchiveBytes ||
		m.Platform != "darwin" || m.Arch != "arm64" ||
		!noted || !marked || dirty {
		return Manifest{}, false
	}
	return m, true
}

// signing is whether the manifest says of its signature what its format allows.
// These words choose what is checked of a package. They never prove it.
func signing(format int, m Manifest, pin signature.Pin) bool {
	switch format {
	case unsignedFormat:
		return m.Signing == "unsigned" && !m.Notarized && m.TeamID == ""
	case signedFormat:
		return m.Signing == "developer-id" && m.Notarized && pin.Trusts(m.TeamID) && m.Repository == repository
	}
	return false
}

// published admits a manifest of the release feed. One that names a later
// format is told apart before anything else in it is read or trusted; without a
// publisher the signed format is such a later one.
func published(value any, pin signature.Pin) (Manifest, Refusal) {
	if format := formatOf(value); format > signedFormat || format == signedFormat && !pin.Set() {
		return Manifest{}, FormatNewer
	}
	manifest, ok := manifestOf(value, pin)
	if !ok || manifest.Repository != repository || !pin.Takes(manifest.TeamID) {
		return Manifest{}, ManifestInvalid
	}
	return manifest, ""
}

// formatOf is the format that a manifest names, 0 for none.
func formatOf(value any) int {
	object, _ := value.(map[string]any)
	schema, _ := object["schema"].(string)
	match := schemaForm.FindStringSubmatch(schema)
	if match == nil {
		return 0
	}
	// Four digits are always a number.
	format, _ := strconv.Atoi(match[1])
	return format
}
