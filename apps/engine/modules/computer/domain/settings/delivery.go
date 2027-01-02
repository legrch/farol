package settings

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The delivery wire (api/desktop/v1) bounds a journal entry more tightly than
// the file does. These are its limits; the file's reader keeps its own.
var (
	wireID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	wireTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z$`)
)

// carriedByWire reports an entry the wire can carry. That the date exists is the
// file reader's check.
func carriedByWire(p *delivery.Pending) bool {
	return wireID.MatchString(p.OperationID) && wireID.MatchString(p.ProfileID) && wireID.MatchString(p.WorkspaceID) &&
		p.RelativePath != "" && len(p.RelativePath) <= 4096 && utf8.ValidString(p.RelativePath) &&
		wireTime.MatchString(p.SubmittedAt) && !strings.HasPrefix(p.SubmittedAt, "0000")
}

// Scope is the composition's own profile and owner.
type Scope struct {
	ProfileID string
	OwnerID   string
}

// Project reads what edit delivery holds of one revision of a document.
func Project(d *document.Object, scope Scope) (delivery.Snapshot, error) {
	snapshot := delivery.Snapshot{
		Revision: d.Count("revision"),
		Current: delivery.Identity{
			ProfileID:  scope.ProfileID,
			OwnerID:    scope.OwnerID,
			ComputerID: d.Text("computer.computerId"),
			Generation: d.Count("computer.generation"),
		},
		VerificationInvalidated: d.Flag("setup.computer.configured") && d.Get("setup.computer.verified") == nil &&
			d.Text("setup.computer.reachable") == "unknown" && d.Flag("setup.computer.outcomeUnknown") &&
			d.Get("setup.computer.unavailable") == nil && d.Text("setup.computer.needsAction") == checkingNeeds,
	}
	if d.Text("setup.computer.reachable") == "reachable" && !d.Flag("setup.computer.outcomeUnknown") {
		snapshot.Checked = d.Text("setup.computer.verified.workspaceId")
	}
	if !uuid.V4(scope.ProfileID) || !wireID.MatchString(scope.OwnerID) {
		return delivery.Snapshot{}, domain.ErrSettingsUnsupported
	}
	if held := d.At("computer.pendingEdit"); held != nil {
		if held.Text("backend") != delivery.Backend || held.Text("profileId") != scope.ProfileID {
			return delivery.Snapshot{}, domain.ErrSettingsUnsupported
		}
		snapshot.Pending = &delivery.Pending{
			Backend:            delivery.Backend,
			OperationID:        held.Text("operationId"),
			ProfileID:          held.Text("profileId"),
			WorkspaceID:        held.Text("workspaceId"),
			RelativePath:       held.Text("relativePath"),
			ComputerGeneration: held.Count("computerGeneration"),
			BeforeSHA256:       held.Text("beforeSha256"),
			SubmittedAt:        held.Text("submittedAt"),
		}
		if !carriedByWire(snapshot.Pending) {
			return delivery.Snapshot{}, domain.ErrSettingsUnsupported
		}
	}
	return snapshot, nil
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
func Replacement(before *document.Object, scope Scope, expected delivery.Snapshot, next *delivery.Pending, invalidate bool) (*document.Object, bool) {
	actual, err := Project(before, scope)
	if err != nil || !actual.Same(expected) || before.Count("revision") >= lastRevision {
		return nil, false
	}
	var pending any
	if next != nil {
		if next.Backend != delivery.Backend || next.ProfileID != scope.ProfileID || next.ComputerGeneration == 0 || !carriedByWire(next) {
			return nil, false
		}
		pending = document.New(
			document.PairOf("operationId", next.OperationID), document.PairOf("workspaceId", next.WorkspaceID), document.PairOf("relativePath", next.RelativePath),
			document.PairOf("computerGeneration", float64(next.ComputerGeneration)), document.PairOf("submittedAt", next.SubmittedAt),
			document.PairOf("backend", delivery.Backend), document.PairOf("profileId", next.ProfileID), document.PairOf("beforeSha256", next.BeforeSHA256))
	}
	candidate := Bumped(before).With("computer.pendingEdit", pending)
	if candidate, err = document.Parse(candidate); err != nil {
		return nil, false
	}
	if !invalidate {
		return candidate, true
	}
	candidate = Stepped(candidate, "computer", document.PairOf("configured", true), document.PairOf("reachable", "unknown"), document.PairOf("verified", nil),
		document.PairOf("needsAction", checkingNeeds), document.PairOf("unavailable", nil), document.PairOf("outcomeUnknown", true))
	if candidate, err = Marked(before, candidate); err == nil {
		if candidate, err = carried(before, candidate, false); err == nil {
			candidate, err = document.Parse(candidate)
		}
	}
	return candidate, err == nil
}
