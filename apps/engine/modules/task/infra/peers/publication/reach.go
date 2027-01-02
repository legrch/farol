package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// reach looks for the shared server and remembers a read of the stored binding,
// from which cut takes a stop and nothing else. The binding is not measured: its
// folder need not exist, since nothing works in it. The approval and the
// generations are those a snapshot has to carry to be whole: no publication gave
// them, and a selection that only stops starts nothing under them.
func (o Owners) reach(ctx context.Context, binding task.Binding) bool {
	if o.Reach == nil || o.Grants.Retained == nil || o.Grants.Scratch == nil || o.Grants.Now == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	agents, err := o.Reach()
	if err != nil {
		return false
	}
	found, err := agents.Reach(ctx, binding)
	// The server that was proven is the only one a stop may go to: one that is not
	// named, is of another home or no longer listens leaves nothing to remember.
	if err != nil || found.Server == (codex.ServerIdentity{}) || found.Socket != codex.ControlSocket(o.Home) ||
		boundaryclient.ServerOf(found.Socket) != found.Server {
		return false
	}
	scratch, err := o.Grants.Scratch(ctx)
	if err != nil {
		return false
	}
	now, program := o.Grants.Now(), found.Program
	read := selectionclient.Published(&publication.Publication{
		Binding:                    binding,
		ExecutablePath:             program.Path,
		ExecutableSHA256:           program.SHA256,
		SocketPath:                 found.Socket,
		ExpectedCodexHome:          o.Home,
		Protocol:                   program.Protocol,
		SchemaSHA256:               program.Handoff.SchemaSHA256,
		Sandbox:                    publication.AgentSandbox,
		ApprovalPolicy:             publication.AgentApproval,
		GrantedAt:                  now,
		ExpiresAt:                  now.Add(stopWindow),
		HostGeneration:             1,
		ComputerGeneration:         1,
		GrantHostGeneration:        1,
		GrantComputerGeneration:    1,
		VerifiedComputerGeneration: 1,
		VerifiedWorkspaceID:        binding.WorkspaceID,
		Access:                     string(selectionclient.WorkspaceWrite),
	})
	read.Selection.ScratchRoot, read.Selection.ScratchDevice, read.Selection.ScratchInode = scratch.Path, scratch.Device, scratch.Inode
	read.Selection.StopOnly, read.Selection.Server = true, found.Server
	read.Interrupt = selectionclient.InterruptQualification{
		Selection: read.Selection,
		Witness: selectionclient.InterruptSchemaWitness{
			Kind:             codex.InterruptKind,
			Protocol:         program.Protocol,
			BaseSchemaSHA256: program.Interrupt.BaseSchemaSHA256,
			SchemaSHA256:     program.Interrupt.SchemaSHA256,
		},
	}
	o.Grants.Retained.retain(*read, reached, now)
	return true
}
