package settings

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Unsupported is a document the edit delivery slot cannot be read from: the
// historical journal is never shown as an empty slot.
var Unsupported = errors.New("settings document has no delivery slot")

const goOwner = "go-owner-v2"

var profile = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// The delivery wire (api/desktop/v1) bounds a journal entry more tightly than
// the file does. These are its limits; the file's reader keeps its own.
var (
	wireID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	wireTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z$`)
)

// carried reports an entry the wire can carry. That the date exists is the
// file reader's check.
func (p Pending) carried() bool {
	return wireID.MatchString(p.OperationID) && wireID.MatchString(p.ProfileID) && wireID.MatchString(p.WorkspaceID) &&
		p.RelativePath != "" && len(p.RelativePath) <= 4096 && utf8.ValidString(p.RelativePath) &&
		wireTime.MatchString(p.SubmittedAt) && !strings.HasPrefix(p.SubmittedAt, "0000")
}

// Scope is the composition's own profile and owner.
type Scope struct{ ProfileID, OwnerID string }

// Pending is the one undelivered guarded edit.
type Pending struct {
	OperationID, ProfileID, WorkspaceID, RelativePath string
	ComputerGeneration                                uint64
	BeforeSHA256, SubmittedAt                         string
}

// Slot is what edit delivery reads of one revision.
type Slot struct {
	Revision                       uint64
	ProfileID, OwnerID, ComputerID string
	Generation                     uint64
	Pending                        *Pending
	// Invalidated says the folder verification was withdrawn while Farol checks
	// folder access.
	Invalidated bool
	// Checked is the folder that passed its check, empty where none did or that
	// was withdrawn.
	Checked string
}

// Same compares two slots by value.
func (s Slot) Same(other Slot) bool {
	a, b := s.Pending, other.Pending
	s.Pending, other.Pending = nil, nil
	return s == other && (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// Project reads the delivery slot of a document.
func Project(d *document.Object, scope Scope) (Slot, error) {
	slot := Slot{
		Revision: d.Count("revision"), ProfileID: scope.ProfileID, OwnerID: scope.OwnerID,
		ComputerID: d.Text("computer.computerId"), Generation: d.Count("computer.generation"),
		Invalidated: d.Flag("setup.computer.configured") && d.Get("setup.computer.verified") == nil &&
			d.Text("setup.computer.reachable") == "unknown" && d.Flag("setup.computer.outcomeUnknown") &&
			d.Get("setup.computer.unavailable") == nil && d.Text("setup.computer.needsAction") == checkingNeeds,
	}
	if d.Text("setup.computer.reachable") == "reachable" && !d.Flag("setup.computer.outcomeUnknown") {
		slot.Checked = d.Text("setup.computer.verified.workspaceId")
	}
	if !profile.MatchString(scope.ProfileID) || !wireID.MatchString(scope.OwnerID) {
		return Slot{}, Unsupported
	}
	if held := d.At("computer.pendingEdit"); held != nil {
		if held.Text("backend") != goOwner || held.Text("profileId") != scope.ProfileID {
			return Slot{}, Unsupported
		}
		slot.Pending = &Pending{
			OperationID: held.Text("operationId"), ProfileID: held.Text("profileId"), WorkspaceID: held.Text("workspaceId"),
			RelativePath: held.Text("relativePath"), ComputerGeneration: held.Count("computerGeneration"),
			BeforeSHA256: held.Text("beforeSha256"), SubmittedAt: held.Text("submittedAt"),
		}
		if !slot.Pending.carried() {
			return Slot{}, Unsupported
		}
	}
	return slot, nil
}

// FolderChecks is every approved folder with when it last passed its check, empty
// where no check of it stands.
func FolderChecks(d *document.Object) map[string]string {
	checks := map[string]string{}
	for _, member := range d.List("computer.workspaces") {
		if folder, ok := member.(*document.Object); ok {
			checks[folder.Text("workspaceId")] = folder.Text("accessCheck.verifiedAt")
		}
	}
	return checks
}

// The largest revision the desktop can count past.
const lastRevision = 1<<53 - 1

// Replacement is the document with the delivery slot replaced over exactly the
// expected one. invalidate withdraws the folder verification with it. The
// second answer is false where the replacement is refused.
func Replacement(before *document.Object, scope Scope, expected Slot, next *Pending, invalidate bool) (*document.Object, bool) {
	actual, err := Project(before, scope)
	if err != nil || !actual.Same(expected) || before.Count("revision") >= lastRevision {
		return nil, false
	}
	var pending any
	if next != nil {
		if next.ProfileID != scope.ProfileID || next.ComputerGeneration == 0 || !next.carried() {
			return nil, false
		}
		pending = document.New(
			kv("operationId", next.OperationID), kv("workspaceId", next.WorkspaceID), kv("relativePath", next.RelativePath),
			kv("computerGeneration", float64(next.ComputerGeneration)), kv("submittedAt", next.SubmittedAt),
			kv("backend", goOwner), kv("profileId", next.ProfileID), kv("beforeSha256", next.BeforeSHA256))
	}
	candidate := bumped(before).With("computer.pendingEdit", pending)
	if candidate, err = document.Parse(candidate); err != nil {
		return nil, false
	}
	if !invalidate {
		return candidate, true
	}
	candidate = step(candidate, "computer", kv("configured", true), kv("reachable", "unknown"), kv("verified", nil),
		kv("needsAction", checkingNeeds), kv("unavailable", nil), kv("outcomeUnknown", true))
	if candidate, err = Marked(before, candidate); err == nil {
		if candidate, err = carried(before, candidate, false); err == nil {
			if candidate, err = retained(before, candidate); err == nil {
				candidate, err = document.Parse(candidate)
			}
		}
	}
	return candidate, err == nil
}
