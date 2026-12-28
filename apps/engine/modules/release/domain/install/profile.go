package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/release/domain/check"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

// An empty slot may retain a completed update profile after the app was
// removed. This admission is intentionally narrower than startup's recovery
// policy. Startup still authenticates the complete history and installed tree.

// ProfileState is what the empty-slot profile inspection observed: a fresh
// (absent) profile, or the fingerprint of the selected directories and the
// exact retained records. The final fence must observe the same state.
type ProfileState struct {
	Fresh       bool
	Fingerprint [32]byte
}

// Build is a retained build identity.
type Build struct {
	Digest  string `json:"digest"`
	Version string `json:"version"`
	BuildID string `json:"buildId"`
}

// Operation is a retained update operation.
type Operation struct {
	ID     string `json:"operationId"`
	Source Build  `json:"source"`
	Target Build  `json:"target"`
}

// SavedManifest is the release manifest retained in the update receipt.
type SavedManifest struct {
	Schema           string `json:"schema"`
	Repository       string `json:"repository"`
	Channel          string `json:"channel"`
	Product          string `json:"product"`
	BundleID         string `json:"bundleId"`
	Version          string `json:"version"`
	BuildVersion     string `json:"buildVersion"`
	SourceCommit     string `json:"sourceCommit"`
	SourceTreeDigest string `json:"sourceTreeDigest"`
	BuildID          string `json:"buildId"`
	ArtifactSha256   string `json:"artifactSha256"`
	ArchiveSha256    string `json:"archiveSha256"`
	ArchiveName      string `json:"archiveName"`
	ArchiveSize      int64  `json:"archiveSize"`
	Platform         string `json:"platform"`
	Arch             string `json:"arch"`
	Signing          string `json:"signing"`
	TeamID           string `json:"teamId,omitempty"`
	Notarized        bool   `json:"notarized"`
	SourceDirty      bool   `json:"sourceDirty"`
}

// Helper is the update helper process recorded in the receipt.
type Helper struct {
	PID          int     `json:"pid"`
	ProcessStart *string `json:"processStart"`
}

// Saved is the retained update receipt (last-update.json).
type Saved struct {
	Schema          string        `json:"schema"`
	Handle          string        `json:"handle"`
	ObservedAt      string        `json:"observedAt"`
	Notes           string        `json:"notes,omitempty"`
	DownloadID      string        `json:"downloadId,omitempty"`
	ArchiveReleased *bool         `json:"archiveReleased,omitempty"`
	Phase           string        `json:"phase"`
	RunningBuildID  string        `json:"runningBuildId"`
	Operation       Operation     `json:"operation"`
	Manifest        SavedManifest `json:"manifest"`
	Helper          *Helper       `json:"helper"`
}

// Journal is the retained operation journal.
type Journal struct {
	Schema      string `json:"schema"`
	Phase       string `json:"phase"`
	OperationID string `json:"operationId"`
	Source      Build  `json:"source"`
	Target      Build  `json:"target"`
}

func validBuild(value Build) bool {
	return digest.Valid(value.Digest) && digest.Valid(value.BuildID) && StableVersion(value.Version)
}

// ParseSaved admits a completed stable update receipt in the exact shape the
// installed startup consumer parses. Whether its helper has exited is the
// caller's observation, made only after this admission. A signed release has to be
// of the pinned team.
func ParseSaved(b []byte, pin signature.Pin) (Saved, bool) {
	var saved Saved
	if json.Unmarshal(b, &saved) != nil || !savedReceipt(b, saved, pin) || saved.Schema != "farol.ready-update/1" || saved.Phase != "completed" || saved.Operation.ID == "" || len(saved.Operation.ID) != 32 || !validBuild(saved.Operation.Source) || !validBuild(saved.Operation.Target) || saved.RunningBuildID != saved.Operation.Target.BuildID || saved.Manifest.Schema != formatOf(saved.Manifest.TeamID) || saved.Manifest.Version != saved.Operation.Target.Version || saved.Manifest.BuildID != saved.Operation.Target.BuildID || saved.Manifest.ArtifactSha256 != saved.Operation.Target.Digest || !BuildVersion(saved.Manifest.BuildVersion) || saved.Helper == nil || saved.Helper.ProcessStart == nil || *saved.Helper.ProcessStart == "" {
		return saved, false
	}
	return saved, true
}

// CandidateAdmitted admits the candidate over the retained update: the same
// verified build, or a newer version with a higher build version. After a signed
// update only its own team may follow.
func CandidateAdmitted(saved Saved, candidate Manifest) bool {
	for _, c := range saved.Operation.ID {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	if saved.Manifest.TeamID != "" && candidate.TeamID != saved.Manifest.TeamID {
		return false
	}
	comparison, valid := CompareVersion(candidate.Version, saved.Operation.Target.Version)
	if !valid || comparison < 0 {
		return false
	}
	if comparison == 0 {
		return candidate.BuildID == saved.Operation.Target.BuildID && candidate.ArtifactSha256 == saved.Operation.Target.Digest && candidate.BuildVersion == saved.Manifest.BuildVersion
	}
	currentBuild, _ := strconv.ParseUint(saved.Manifest.BuildVersion, 10, 64)
	nextBuild, err := strconv.ParseUint(candidate.BuildVersion, 10, 64)
	return err == nil && nextBuild > currentBuild
}

// JournalAdmitted admits the completed journal of the retained operation.
func JournalAdmitted(b []byte, saved Saved) bool {
	var journal Journal
	return json.Unmarshal(b, &journal) == nil && savedJournal(b, journal) && journal.Schema == "farol.installed-update-journal/1" && journal.Phase == "completed" && journal.OperationID == saved.Operation.ID && journal.Source == saved.Operation.Source && journal.Target == saved.Operation.Target
}

// BindingAdmitted admits exactly the shared slot binding of the retained
// operation in its sorted compact form with a trailing newline.
func BindingAdmitted(b []byte, saved Saved) bool {
	ordered := func(value Build) any {
		return struct {
			BuildID string `json:"buildId"`
			Digest  string `json:"digest"`
			Version string `json:"version"`
		}{value.BuildID, value.Digest, value.Version}
	}
	expected, _ := json.Marshal(struct {
		InstallLocation string `json:"installLocation"`
		OperationID     string `json:"operationId"`
		Schema          string `json:"schema"`
		Source          any    `json:"source"`
		Target          any    `json:"target"`
	}{"shared", saved.Operation.ID, "farol.installed-operation-slot/1", ordered(saved.Operation.Source), ordered(saved.Operation.Target)})
	return bytes.Equal(b, append(expected, '\n'))
}

// Fingerprint binds the selected directory identities and the exact records,
// each item preceded by a zero byte.
func Fingerprint(items ...[]byte) [32]byte {
	var all []byte
	for _, item := range items {
		all = append(all, 0)
		all = append(all, item...)
	}
	return sha256.Sum256(all)
}

// AdoptedBaseline admits an adoption record for the shared slot and this
// profile whose manifest the candidate supersedes or equals exactly. This form is
// the one of an unsigned copy; a signed copy has SignedRecords.
func AdoptedBaseline(raw []byte, profile string, candidate Manifest) bool {
	fields, ok := object(raw, []string{"schema", "slot", "userData", "manifest", "adoptedAt"}, nil)
	if !ok {
		return false
	}
	for key, expected := range map[string]string{"schema": "farol.adopted-baseline/1", "slot": Slot, "userData": profile} {
		value, valid := text(fields, key)
		if !valid || value != expected {
			return false
		}
	}
	adoptedAt, valid := text(fields, "adoptedAt")
	if !valid || !check.Fits(adoptedAt, 0, 64) {
		return false
	}
	values, valid := ManifestValues(fields["manifest"], false, signature.Pin{})
	if !valid {
		return false
	}
	return follows(values, candidate)
}

// follows is whether the candidate may come after the build of a baseline: the
// same build with the same bytes, or a higher version with a higher build version.
func follows(baseline map[string]string, candidate Manifest) bool {
	comparison, valid := CompareVersion(candidate.Version, baseline["version"])
	if !valid || comparison < 0 {
		return false
	}
	if comparison == 0 {
		return baseline["buildVersion"] == candidate.BuildVersion && baseline["buildId"] == candidate.BuildID && baseline["artifactSha256"] == candidate.ArtifactSha256
	}
	adoptedBuild, adoptedErr := strconv.ParseUint(baseline["buildVersion"], 10, 64)
	candidateBuild, candidateErr := strconv.ParseUint(candidate.BuildVersion, 10, 64)
	return adoptedErr == nil && candidateErr == nil && candidateBuild > adoptedBuild
}

func savedBuild(raw []byte, build Build) bool {
	fields, ok := object(raw, []string{"digest", "version", "buildId"}, nil)
	if !ok || !validBuild(build) {
		return false
	}
	for key, expected := range map[string]string{"digest": build.Digest, "version": build.Version, "buildId": build.BuildID} {
		value, valid := text(fields, key)
		if !valid || value != expected {
			return false
		}
	}
	return true
}

func savedOperation(raw []byte, operation Operation) bool {
	fields, ok := object(raw, []string{"operationId", "source", "target"}, nil)
	if !ok || !HexString(operation.ID, 32) || !savedBuild(fields["source"], operation.Source) || !savedBuild(fields["target"], operation.Target) {
		return false
	}
	id, valid := text(fields, "operationId")
	return valid && id == operation.ID
}

func retainedManifest(raw []byte, saved Saved, pin signature.Pin) bool {
	values, valid := ManifestValues(raw, true, pin)
	return valid &&
		values["teamId"] == saved.Manifest.TeamID &&
		values["version"] == saved.Manifest.Version &&
		values["buildVersion"] == saved.Manifest.BuildVersion &&
		values["buildId"] == saved.Manifest.BuildID &&
		values["artifactSha256"] == saved.Manifest.ArtifactSha256
}

func savedReceipt(raw []byte, saved Saved, pin signature.Pin) bool {
	required := []string{"schema", "handle", "manifest", "operation", "observedAt", "phase", "runningBuildId"}
	optional := []string{"notes", "downloadId", "archiveReleased", "helper"}
	fields, ok := object(raw, required, optional)
	if !ok || !savedOperation(fields["operation"], saved.Operation) || !retainedManifest(fields["manifest"], saved, pin) {
		return false
	}
	for key, expected := range map[string]string{"schema": saved.Schema, "phase": saved.Phase, "runningBuildId": saved.RunningBuildID} {
		value, valid := text(fields, key)
		if !valid || value != expected {
			return false
		}
	}
	handle, valid := text(fields, "handle")
	if !valid || !check.Fits(handle, 0, 4096) {
		return false
	}
	observed, valid := text(fields, "observedAt")
	if !valid || !check.Fits(observed, 0, 64) {
		return false
	}
	if _, exists := fields["notes"]; exists {
		notes, valid := text(fields, "notes")
		if !valid || !check.Fits(notes, 0, 4096) {
			return false
		}
	}
	if _, exists := fields["downloadId"]; exists {
		id, valid := text(fields, "downloadId")
		if !valid || !HexString(id, 32) {
			return false
		}
	}
	if _, exists := fields["archiveReleased"]; exists {
		if _, valid := boolean(fields, "archiveReleased"); !valid {
			return false
		}
	}
	helper, exists := fields["helper"]
	if !exists || saved.Helper == nil {
		return false
	}
	helperFields, valid := object(helper, []string{"pid", "processStart"}, nil)
	if !valid || saved.Helper.PID < 2 || int64(saved.Helper.PID) > 9007199254740991 {
		return false
	}
	var pid int64
	if json.Unmarshal(helperFields["pid"], &pid) != nil || pid != int64(saved.Helper.PID) {
		return false
	}
	start, valid := text(helperFields, "processStart")
	return valid && saved.Helper.ProcessStart != nil && start == *saved.Helper.ProcessStart && check.Fits(start, 1, 128)
}

func savedJournal(raw []byte, journal Journal) bool {
	fields, ok := object(raw, []string{"schema", "phase", "operationId", "source", "target"}, nil)
	if !ok || !savedBuild(fields["source"], journal.Source) || !savedBuild(fields["target"], journal.Target) {
		return false
	}
	for key, expected := range map[string]string{"schema": journal.Schema, "phase": journal.Phase, "operationId": journal.OperationID} {
		value, valid := text(fields, key)
		if !valid || value != expected {
			return false
		}
	}
	return true
}
