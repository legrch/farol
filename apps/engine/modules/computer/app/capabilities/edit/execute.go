package edit

import (
	"context"
	"errors"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

const (
	textBytes    = 256 * 1024
	requestBytes = 512 * 1024
	// editTexts is how many texts one edit may change. The mutation itself takes
	// more (mutation.MaxEdits), from a connector.
	editTexts = 128
	// publicationFrame is what a request spends on its publication beside the
	// publication's own values, which need no escaping, as shaped requires: 128
	// bytes for its name, the names of its fields, their quotes and a separator,
	// less the 14 bytes of the "Operation" wrapper that RequestSize counts and a
	// request does not have.
	publicationFrame = 128 - 14
)

// errAttemptConsumed is every refusal to start an attempt. It is deliberately
// unclassified, so no adapter reads it as a refusal that may be retried.
var errAttemptConsumed = errors.New("settings_mutation_attempt_consumed")

// Execute makes the one attempt of an operation. Once admitted, the operation
// ID is consumed whatever follows: a failure before execution settles the record
// with that refusal, and a failure after execution started is never settled.
func (e *Capability) Execute(ctx context.Context, params capabilityport.SettingsEditsExecuteParams) (*mutation.Outcome, error) {
	in := params.Input

	operation, path := params.Selected.OperationID, in.Operation.RelativePath
	if !e.open(ctx) || e.d.Sizes.Sizes() == nil || !e.shaped(operation, in) {
		return nil, invalid()
	}
	// Refuse before the renewal can wait on the effects gate a recovery Open
	// holds. The admission decides again.
	early, err := e.d.Ledger.CheckEdit(ctx)
	if err != nil || early != ledger.Admitted {
		return nil, errAttemptConsumed
	}
	if err := e.d.Renew.Refresh(ctx); err != nil {
		return nil, err
	}
	generation, err := e.bound(in)
	if err != nil {
		return nil, err
	}
	// One ledger critical section rechecks every exclusion, the ceiling
	// included, and inserts the pending record; the claim follows outside it.
	admitted, err := e.d.Ledger.AdmitEdit(ctx, repoport.EditParams{
		Operation: operation,
		Edit: ledger.Edit{
			Workspace:  in.WorkspaceID,
			Path:       path,
			Generation: generation,
		},
	})
	if err != nil {
		return nil, err
	}
	if admitted.Refusal != ledger.Admitted {
		return nil, errAttemptConsumed
	}
	refuse := func(err error) (*mutation.Outcome, error) {
		admitted.Admission.Finish(ctx, repoport.SettingsFinishParams{
			Outcome: ledger.Outcome{
				Failure: err,
				Settled: true,
			},
			Observer: nil,
		})
		return nil, err
	}
	if err := validate(in); err != nil {
		return refuse(err)
	}
	execution, err := e.d.Engine.SettingsEngine().Open(ctx, capabilityport.SettingsOpenParams{
		Operation:   operation,
		Generation:  generation,
		Publication: in.Authority,
	})
	if err != nil {
		return refuse(err)
	}
	// The effect may have happened from here on: the record keeps its
	// observer, never the edit, and only a durable terminal settles it.
	out, err := execution.Execute(ctx, capabilityport.SettingsExecutionExecuteParams{
		Workspace: in.WorkspaceID,
		Edit:      in.Operation,
	})
	out, err = disclosed(mutation.Asked{
		OperationID:        operation,
		WorkspaceID:        in.WorkspaceID,
		RelativePath:       path,
		ComputerGeneration: generation,
	}, out, err)
	admitted.Admission.Finish(ctx, repoport.SettingsFinishParams{
		Outcome: ledger.Outcome{
			Failure: err,
			Settled: out.Settled(),
		},
		Observer: execution.Observer(),
	})
	return out, err
}

// shaped reports an edit whose every part keeps its form and its own bound. It
// is judged before the ledger is asked; whether the edit makes sense is judged
// only once the operation ID is admitted.
func (e *Capability) shaped(operation string, in capabilityport.EditInput) bool {
	edit := in.Operation
	if !identity.OperationID(operation) || !identity.OperationID(in.WorkspaceID) || !e.published(in.Authority) || !bounded(edit.RelativePath, 1, pathBytes) ||
		!mutation.SHA256(edit.ExpectedSHA256) || len(edit.Edits) < 1 || len(edit.Edits) > editTexts {
		return false
	}
	for _, text := range edit.Edits {
		if !bounded(text.OldText, 1, textBytes) || !bounded(text.NewText, 0, textBytes) {
			return false
		}
	}
	return true
}

func (e *Capability) published(p identity.Publication) bool {
	return decimal(p.Fence) && decimal(p.StoreRevision) && decimal(p.SettingsRevision) && decimal(p.Generation) &&
		mutation.SHA256(p.ApprovalDigest) && identity.OperationID(p.PublishOperationID)
}

func decimal(text string) bool {
	n, err := strconv.ParseUint(text, 10, 64)
	return err == nil && strconv.FormatUint(n, 10) == text
}

// bound judges the encoded size of the whole request, its publication included,
// and reads the Computer generation it is made for.
func (e *Capability) bound(in capabilityport.EditInput) (uint64, error) {
	size, err := e.d.Sizes.Sizes().RequestSize(clientport.MutationDigestInput{
		WorkspaceID: in.WorkspaceID,
		Operation:   in.Operation,
	})
	if err != nil || size+publicationSize(in.Authority) > requestBytes {
		return 0, invalid()
	}
	generation, err := strconv.ParseUint(in.Authority.Generation, 10, 64)
	if err != nil || generation > mutation.MaxSafeInteger {
		return 0, invalid()
	}
	return generation, nil
}

// publicationSize is the encoded size of a publication.
func publicationSize(p identity.Publication) int {
	return publicationFrame + len(p.Fence) + len(p.StoreRevision) + len(p.SettingsRevision) + len(p.Generation) + len(p.ApprovalDigest) + len(p.PublishOperationID)
}

// validate judges the edit itself.
func validate(in capabilityport.EditInput) error {
	if !mutation.Identifier(in.WorkspaceID, 120) {
		return invalid()
	}
	return mutation.ValidateInput(in.Operation)
}
