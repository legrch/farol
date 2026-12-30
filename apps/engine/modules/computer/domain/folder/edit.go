package folder

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Edit fixes the workspace, file version and requested change before any
// admission or authority callback. Only its fingerprint goes to the journal.
type Edit struct {
	workspace string
	operation mutation.Operation
}

func NewEdit(workspace string, op mutation.Operation) (Edit, error) {
	if !mutation.Identifier(workspace, 120) || mutation.ValidateInput(op) != nil || op.Kind() == mutation.ScratchKind {
		return Edit{}, authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	return Edit{workspace: workspace, operation: op.Clone()}, nil
}

func (e Edit) Workspace() string             { return e.workspace }
func (e Edit) Path() string                  { return e.operation.Path() }
func (e Edit) Kind() mutation.Kind           { return e.operation.Kind() }
func (e Edit) Operation() mutation.Operation { return e.operation.Clone() }

// ScratchFile confines a self-test edit to the run's own check file.
func (e Edit) ScratchFile(workspace, run string) bool {
	return e.workspace == workspace && e.Path() == mutation.ScratchPath(run)+"/check.txt"
}

// Binding records the original owner or connector selection. Changing the
// workspace, path, generation or request does not create another operation ID.
func (e Edit) Binding(id mutation.Identity, generation uint64, origin mutation.ConnectorOrigin, digest string) mutation.Binding {
	return mutation.Binding{Identity: id, WorkspaceID: e.workspace, RelativePath: e.Path(),
		ComputerGeneration: generation, Connector: origin, RequestDigest: digest}
}
