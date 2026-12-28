// Package verification judges what an unpacked package says of itself, and what
// was measured in it, against the manifest of the release it was asked for.
package verification

import (
	"bytes"
	"encoding/json"
	"regexp"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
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

	coreEntry      = "core-artifact.json"
	binaryEntry    = "farol-backend"
	extractorEntry = "update-archive.py"
	minBinary      = 64
	maxBinary      = 128 * 1024 * 1024
)

var (
	// submissionForm is how the notary names a submission.
	submissionForm = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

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
// Older generations of a package do not fit the slot of this product any more. The
// eighth is always signed and notarized, the ones before it never.
func Claims(artifact []byte, m selection.Manifest) (core, ok bool) {
	a := read(artifact)
	generation, whole := document.Whole(a["schema"])
	signing, _ := a["signing"].(map[string]any)
	form := generation == 6 || generation == 7
	if m.TeamID != "" {
		form = generation == 8 && signed(signing, m)
	}
	return generation >= 7, whole && form &&
		a["product"] == m.Product && a["bundleId"] == m.BundleID && a["version"] == m.Version &&
		a["buildVersion"] == m.BuildVersion && a["sourceCommit"] == m.SourceCommit &&
		a["sourceTreeDigest"] == m.SourceTreeDigest && a["buildId"] == m.BuildID &&
		a["artifactSha256"] == m.ArtifactSha256 && a["sourceDirty"] == false && a["notarized"] == m.Notarized &&
		a["updateChannel"] == Channel(m.Channel) && signing["kind"] == m.Signing
}

// signed is whether the package says that the publisher of the release signed it,
// and that a notary saw it. It says so; what macOS says of it is asked elsewhere.
func signed(signing map[string]any, m selection.Manifest) bool {
	submission, _ := signing["notarySubmissionId"].(string)
	_, derived := digest(signing["derivativeSha256"])
	return document.Exactly(signing, []string{"kind", "teamId", "identifier", "runtimeBytes", "derivativeSha256", "notarySubmissionId"}) &&
		signing["teamId"] == m.TeamID && signing["identifier"] == signature.BundleID &&
		signing["runtimeBytes"] == "signed-vendor-derivative" && derived && submissionForm.MatchString(submission)
}

// CoreDigest is the digest that the build manifest gives of core-artifact.json.
func CoreDigest(manifest []byte) (string, bool) { return entryDigest(manifest, coreEntry) }

// ExtractorDigest is the digest that the build manifest gives of the extractor.
func ExtractorDigest(manifest []byte) (string, bool) { return entryDigest(manifest, extractorEntry) }

func entryDigest(manifest []byte, entry string) (string, bool) {
	hashes, _ := read(manifest)["entrySha256"].(map[string]any)
	return digest(hashes[entry])
}

// ToolDigests requires both scripts to be present once in the same entry
// list as the engine. Their digests still have to match the measured files.
func ToolDigests(manifest []byte) (string, string, bool) {
	const verifier = "update-package.mjs"
	entries := read(manifest)["entries"]
	extractor, first := ExtractorDigest(manifest)
	script, second := entryDigest(manifest, verifier)
	if !first || !second || !once(entries, extractorEntry) || !once(entries, verifier) {
		return "", "", false
	}
	return extractor, script, true
}

// Describes is what the build manifest inside an application says of it, if that
// is the running build. It is only as good as the measurement of the application.
func Describes(manifest []byte, running release.Build, goos, goarch string) (selection.Manifest, bool) {
	e := read(manifest)
	member := func(name string) string { text, _ := e[name].(string); return text }
	m := selection.Manifest{
		Product: member("product"), BundleID: member("bundleId"), Version: member("version"), BuildID: member("buildId"),
		SourceCommit: member("sourceCommit"), SourceTreeDigest: member("sourceTreeDigest"),
		ArtifactSha256: running.Digest, Platform: goos, Arch: goarch,
	}
	return m, running.Digest != "" && running.Version != "" && running.BuildID != "" && m.Version == running.Version && m.BuildID == running.BuildID &&
		m.Product != "" && m.BundleID != "" && m.SourceCommit != "" && m.SourceTreeDigest != ""
}

// Binary describes the admitted engine executable.
type Binary struct {
	Digest string
	Size   int64
}

// CoreClaims binds the engine in the package to the release: the build manifest
// and the engine's own declaration name the same build, and the same bytes.
func CoreClaims(manifest, core []byte, m selection.Manifest) bool {
	_, ok := CoreExecutable(manifest, core, m)
	return ok
}

// CoreExecutable returns the executable described by a valid core declaration.
// The caller must separately verify CoreDigest against the core document bytes.
func CoreExecutable(manifest, core []byte, m selection.Manifest) (Binary, bool) {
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
	ok := whole && generation == 4 && e["sourceMode"] == "head-exact" && e["inputExact"] == true && e["dirty"] == false && ledger &&
		e["product"] == m.Product && e["bundleId"] == m.BundleID && e["version"] == m.Version && e["buildId"] == m.BuildID &&
		e["sourceCommit"] == m.SourceCommit && e["sourceTreeDigest"] == m.SourceTreeDigest &&
		once(e["entries"], coreEntry) && once(e["entries"], binaryEntry) && embeds(manifest, core) &&
		document.Exactly(c, []string{"schema", "build", "binary"}) && c["schema"] == "farol-core-artifact/1" &&
		document.Exactly(build, []string{"buildId", "sourceSHA", "sourceTreeDigest", "platform"}) &&
		build["buildId"] == m.BuildID && build["sourceSHA"] == m.SourceCommit && build["sourceTreeDigest"] == m.SourceTreeDigest &&
		document.Exactly(platform, []string{"goos", "goarch"}) && platform["goos"] == m.Platform && platform["goarch"] == m.Arch &&
		document.Exactly(binary, []string{"path", "size", "sha256"}) && binary["path"] == binaryEntry &&
		sized && size >= minBinary && size <= maxBinary && digested && hashes[binaryEntry] == binaryDigest && listed
	if !ok {
		return Binary{}, false
	}
	return Binary{Digest: binaryDigest, Size: int64(size)}, true
}

// Measured is whether what was measured in the unpacked bundle is the release. Of
// a signed one the team has to be measured too: no verifier does so yet, and so no
// signed package is admitted.
func Measured(output []byte, m selection.Manifest) bool {
	a := read(output)
	if m.TeamID != "" && a["teamId"] != m.TeamID {
		return false
	}
	return a["product"] == m.Product && a["bundleId"] == m.BundleID && a["version"] == m.Version &&
		a["buildVersion"] == m.BuildVersion && a["buildId"] == m.BuildID && a["sourceCommit"] == m.SourceCommit &&
		a["sourceTreeDigest"] == m.SourceTreeDigest && a["artifactSha256"] == m.ArtifactSha256 &&
		a["updateChannel"] == Channel(m.Channel) && a["signing"] == m.Signing && a["notarized"] == m.Notarized
}

// read is the JSON object in data, or nil, which has no member.
func read(data []byte) map[string]any {
	value, _ := document.Decode(data)
	object, _ := value.(map[string]any)
	return object
}

func digest(value any) (string, bool) {
	text, _ := value.(string)
	return text, hexdigest.Valid(text)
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
