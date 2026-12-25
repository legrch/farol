// Package verification judges what an unpacked package says of itself, and what
// was measured in it, against the manifest of the release it was asked for.
package verification

import (
	"bytes"
	"encoding/json"
	"regexp"

	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

const (
	// App and Artifact are the two entries of a package.
	App      = "Farol.app"
	Artifact = "artifact.json"
	// Resources is the folder of the bundle that holds the next two.
	Resources = App + "/Contents/Resources/app"
	Manifest  = Resources + "/build-manifest.json"
	Core      = Resources + "/core-artifact.json"

	// MaxDocumentBytes and MaxCoreBytes bound what is read of a package.
	MaxDocumentBytes = 65536
	MaxCoreBytes     = 8192

	coreEntry   = "core-artifact.json"
	binaryEntry = "farol-backend"
	minBinary   = 64
	maxBinary   = 128 * 1024 * 1024
)

var digestForm = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Channel is the name that the inside of a package has for a release channel.
func Channel(channel selection.Channel) string {
	if channel == selection.OwnerBeta {
		return "github-owner-beta"
	}
	return "github-stable"
}

// Extracted is whether the extractor says that it wrote exactly these paths.
func Extracted(output []byte, app, artifact string) bool {
	object := read(output)
	return object["appPath"] == app && object["artifactPath"] == artifact
}

// Claims is whether artifact.json describes the release. core says that the
// package has a Go engine, which must then be judged by CoreDigest and CoreClaims.
// Older generations of a package do not fit the slot of this product any more.
func Claims(artifact []byte, m selection.Manifest) (core, ok bool) {
	a := read(artifact)
	generation, whole := document.Whole(a["schema"])
	signing, _ := a["signing"].(map[string]any)
	return generation == 7, whole && (generation == 6 || generation == 7) &&
		a["product"] == m.Product && a["bundleId"] == m.BundleID && a["version"] == m.Version &&
		a["buildVersion"] == m.BuildVersion && a["sourceCommit"] == m.SourceCommit &&
		a["sourceTreeDigest"] == m.SourceTreeDigest && a["buildId"] == m.BuildID &&
		a["artifactSha256"] == m.ArtifactSha256 && a["sourceDirty"] == false && a["notarized"] == m.Notarized &&
		a["updateChannel"] == Channel(m.Channel) && signing["kind"] == m.Signing
}

// CoreDigest is the digest that the build manifest gives of core-artifact.json.
func CoreDigest(manifest []byte) (string, bool) {
	hashes, _ := read(manifest)["entrySha256"].(map[string]any)
	return digest(hashes[coreEntry])
}

// CoreClaims binds the engine in the package to the release: the build manifest
// and the engine's own declaration name the same build, and the same bytes.
func CoreClaims(manifest, core []byte, m selection.Manifest) bool {
	e, c := read(manifest), read(core)
	build, _ := c["build"].(map[string]any)
	platform, _ := build["platform"].(map[string]any)
	binary, _ := c["binary"].(map[string]any)
	hashes, _ := e["entrySha256"].(map[string]any)
	generation, whole := document.Whole(e["schema"])
	size, sized := document.Whole(binary["size"])
	binaryDigest, digested := digest(binary["sha256"])
	_, ledger := digest(e["inputLedgerSha256"])
	_, listed := digest(hashes[coreEntry])
	return whole && generation == 4 && e["sourceMode"] == "head-exact" && e["inputExact"] == true && e["dirty"] == false && ledger &&
		e["product"] == m.Product && e["bundleId"] == m.BundleID && e["version"] == m.Version && e["buildId"] == m.BuildID &&
		e["sourceCommit"] == m.SourceCommit && e["sourceTreeDigest"] == m.SourceTreeDigest &&
		once(e["entries"], coreEntry) && once(e["entries"], binaryEntry) && embeds(manifest, core) &&
		document.Exactly(c, []string{"schema", "build", "binary"}) && c["schema"] == "farol-core-artifact/1" &&
		document.Exactly(build, []string{"buildId", "sourceSHA", "sourceTreeDigest", "platform"}) &&
		build["buildId"] == m.BuildID && build["sourceSHA"] == m.SourceCommit && build["sourceTreeDigest"] == m.SourceTreeDigest &&
		document.Exactly(platform, []string{"goos", "goarch"}) && platform["goos"] == m.Platform && platform["goarch"] == m.Arch &&
		document.Exactly(binary, []string{"path", "size", "sha256"}) && binary["path"] == binaryEntry &&
		sized && size >= minBinary && size <= maxBinary && digested && hashes[binaryEntry] == binaryDigest && listed
}

// Measured is whether what was measured in the unpacked bundle is the release.
func Measured(output []byte, m selection.Manifest) bool {
	a := read(output)
	return a["product"] == m.Product && a["bundleId"] == m.BundleID && a["version"] == m.Version &&
		a["buildVersion"] == m.BuildVersion && a["buildId"] == m.BuildID && a["sourceCommit"] == m.SourceCommit &&
		a["sourceTreeDigest"] == m.SourceTreeDigest && a["artifactSha256"] == m.ArtifactSha256 &&
		a["signing"] == m.Signing && a["notarized"] == m.Notarized
}

// read is the JSON object in data, or nil, which has no member.
func read(data []byte) map[string]any {
	value, _ := document.Decode(data)
	object, _ := value.(map[string]any)
	return object
}

func digest(value any) (string, bool) {
	text, _ := value.(string)
	return text, digestForm.MatchString(text)
}

func once(value any, entry string) bool {
	entries, _ := value.([]any)
	count := 0
	for _, each := range entries {
		if each == entry {
			count++
		}
	}
	return count == 1
}

// embeds is whether the manifest repeats the declaration, member for member in
// the same order.
func embeds(manifest, core []byte) bool {
	var object map[string]json.RawMessage
	var inside, beside bytes.Buffer
	return json.Unmarshal(manifest, &object) == nil && json.Compact(&inside, object["core"]) == nil &&
		json.Compact(&beside, core) == nil && bytes.Equal(inside.Bytes(), beside.Bytes())
}
