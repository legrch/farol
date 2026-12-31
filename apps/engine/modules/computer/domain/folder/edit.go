package folder

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Edit fixes the workspace, file version and requested change before any
// admission or authority callback. Only its fingerprint goes to the journal.
type Edit struct {
	workspace string
	operation mutation.Operation
}

func NewEdit(workspace string, op mutation.Operation) (Edit, error) {
	if !mutation.Identifier(workspace, 120) || mutation.ValidateInput(op) != nil {
		return Edit{}, authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	return Edit{workspace: workspace, operation: op.Clone()}, nil
}

func (e Edit) Workspace() string             { return e.workspace }
func (e Edit) Path() string                  { return e.operation.Path() }
func (e Edit) Kind() mutation.Kind           { return e.operation.Kind() }
func (e Edit) Operation() mutation.Operation { return e.operation.Clone() }

// Binding records the original owner or connector selection. Changing the
// workspace, path, generation or request does not create another operation ID.
func (e Edit) Binding(id mutation.Identity, generation uint64, origin mutation.ConnectorOrigin, digest string) mutation.Binding {
	return mutation.Binding{Identity: id, WorkspaceID: e.workspace, RelativePath: e.Path(),
		ComputerGeneration: generation, Connector: origin, RequestDigest: digest}
}

// Choice is the folder a file is being chosen in, as it was when the choice was
// asked for.
type Choice struct {
	WorkspaceID, Root string
	Generation        uint64
}

// Holds reports w, the folder as it now stands under generation, still approved
// at the path and generation the file was asked for.
func (c Choice) Holds(w *snapshot.Workspace, generation uint64) bool {
	return w != nil && generation == c.Generation && w.Root == c.Root
}

// Preview is what the owner reviews before an edit.
type Preview struct {
	OperationID, WorkspaceID, RelativePath string
	Bytes                                  uint64
	BeforeSHA256, ExpiresAt                string
}

// Mutation is the outcome of an edit as the owner is shown it.
type Mutation struct {
	OperationID, WorkspaceID string
	Written
	ResultRetention string
	Redelivered     bool
}

// Pending is the edit the document says is still undelivered. An empty
// Backend is an edit of the historical journal.
type Pending struct {
	Backend, OperationID, ProfileID string
	WorkspaceID, RelativePath       string
	BeforeSHA256, SubmittedAt       string
	ComputerGeneration              uint64
}

// PendingOf is the undelivered edit of the document, false without one.
func PendingOf(current *document.Object) (Pending, bool) {
	if current == nil {
		return Pending{}, false
	}
	held := current.At("computer.pendingEdit")
	if held == nil {
		return Pending{}, false
	}
	return Pending{Backend: held.Text("backend"), OperationID: held.Text("operationId"), ProfileID: held.Text("profileId"),
		WorkspaceID: held.Text("workspaceId"), RelativePath: held.Text("relativePath"), BeforeSHA256: held.Text("beforeSha256"),
		SubmittedAt: held.Text("submittedAt"), ComputerGeneration: held.Count("computerGeneration")}, true
}

// Unsettled reports the phase of an edit's record that may have taken effect.
func Unsettled(phase string) bool {
	return phase == "prepared" || phase == "outcome_unknown"
}
