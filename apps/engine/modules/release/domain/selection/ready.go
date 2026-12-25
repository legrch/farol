package selection

import (
	"regexp"
	"slices"
	"unicode/utf8"
)

const (
	maxHandle  = 4096
	maxProcess = 128
)

var idForm = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Running is the build that asks, as measured in its slot: Artifact is
// the digest of the installed tree.
type Running struct {
	Installed
	Channel                                           Channel
	BuildID, SourceCommit, SourceTreeDigest, Artifact string
}

// Kept is a package that an earlier run or an older Farol saved as ready.
type Kept struct {
	Handle, Notes string
	Manifest      Manifest
	// Engaged is whether an operation, a preparation or a helper refers to the
	// package, or its archive was given up.
	Engaged bool
}

// ReadKept reads a farol.ready-update/1 record. The record holds no authority:
// the package must still be verified under its handle before it is offered.
func ReadKept(record []byte) (Kept, Refusal) {
	value, _ := decode(record)
	object, _ := value.(map[string]any)
	if !keptShape(object) {
		return Kept{}, RecordInvalid
	}
	handle, _ := object["handle"].(string)
	notes, _ := object["notes"].(string)
	manifest, ok := manifestOf(object["manifest"])
	if !ok || handle == "" || units(handle) > maxHandle {
		return Kept{}, RetainedManifestInvalid
	}
	kept := Kept{Handle: handle, Notes: notes, Manifest: manifest, Engaged: object["archiveReleased"] == true || object["helper"] != nil}
	// Whatever the package was prepared for must be this package.
	for _, key := range []string{"operation", "preparation"} {
		operation, engaged := object[key].(map[string]any)
		if !engaged {
			continue
		}
		kept.Engaged = true
		target, _ := operation["target"].(map[string]any)
		if target["digest"] != manifest.ArtifactSha256 || target["version"] != manifest.Version || target["buildId"] != manifest.BuildID {
			return Kept{}, RetainedManifestInvalid
		}
	}
	return kept, ""
}

// Superseded reports whether the running build is this package or a later one,
// so that the package may be given up unused. Only a package nothing refers to
// and no download still names can be.
func (k Kept) Superseded(running Running, downloading bool) bool {
	m := k.Manifest
	if k.Engaged || downloading || m.Repository != repository || m.Channel != running.Channel || !running.valid() {
		return false
	}
	order, _ := Compare(m.Version, running.Version)
	if order < 0 {
		return decimal(m.BuildVersion, running.BuildVersion) < 0
	}
	return order == 0 && m.BuildVersion == running.BuildVersion && m.BuildID == running.BuildID &&
		m.SourceCommit == running.SourceCommit && m.SourceTreeDigest == running.SourceTreeDigest &&
		m.ArtifactSha256 == running.Artifact
}

// Offered refuses a package that is no update of the running build.
func (k Kept) Offered(running Running) Refusal {
	if !running.Precedes(k.Manifest) {
		return RetainedVersionMismatch
	}
	return ""
}

var (
	keptRequired = []string{"schema", "handle", "manifest", "operation"}
	keptOptional = []string{"notes", "downloadId", "preparation", "archiveReleased", "helper"}
)

// keptShape is the strict record that every release since v0.5.29 writes. Its
// reader has always measured text in characters, not in UTF-16 units.
func keptShape(object map[string]any) bool {
	for _, key := range keptRequired {
		if _, ok := object[key]; !ok {
			return false
		}
	}
	for key, value := range object {
		if !slices.Contains(keptRequired, key) && !slices.Contains(keptOptional, key) || !keptField(key, value) {
			return false
		}
	}
	return true
}

func keptField(key string, value any) bool {
	text, written := value.(string)
	switch key {
	case "schema":
		return text == "farol.ready-update/1"
	case "handle":
		return written && utf8.RuneCountInString(text) <= maxHandle
	case "notes":
		return written && utf8.RuneCountInString(text) <= maxNoteUnits
	case "downloadId":
		return idForm.MatchString(text)
	case "operation":
		return value == nil || operationShape(value)
	case "preparation":
		return operationShape(value)
	case "archiveReleased":
		_, marked := value.(bool)
		return marked
	case "helper":
		return value == nil || helperShape(value)
	}
	return true
}

func operationShape(value any) bool {
	object, _ := value.(map[string]any)
	id, _ := object["operationId"].(string)
	return exactly(object, []string{"operationId", "source", "target"}) && idForm.MatchString(id) &&
		buildShape(object["source"]) && buildShape(object["target"])
}

func buildShape(value any) bool {
	object, _ := value.(map[string]any)
	digest, _ := object["digest"].(string)
	build, _ := object["buildId"].(string)
	version, written := object["version"].(string)
	return exactly(object, []string{"digest", "version", "buildId"}) && digestForm.MatchString(digest) &&
		digestForm.MatchString(build) && written && utf8.RuneCountInString(version) <= maxVersionBytes
}

func helperShape(value any) bool {
	object, _ := value.(map[string]any)
	pid, counted := whole(object["pid"])
	start, written := object["processStart"].(string)
	return exactly(object, []string{"pid", "processStart"}) && counted && pid >= 2 &&
		(object["processStart"] == nil || written && start != "" && utf8.RuneCountInString(start) <= maxProcess)
}
