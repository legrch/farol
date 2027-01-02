package delivery

import "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"

// Unknown is the outcome of a pending edit that nobody can tell.
func (p Pending) Unknown() *mutation.Outcome {
	return &mutation.Outcome{
		OperationID:        p.OperationID,
		WorkspaceID:        p.WorkspaceID,
		ComputerGeneration: p.ComputerGeneration,
		Phase:              "outcome_unknown",
		Publication:        "memory_only",
		Failure: &mutation.Failure{
			Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
			Source: "operation-store",
		},
	}
}

// Answered reports that r is an outcome of exactly this pending edit, made for
// the owner on the computer.
func (p Pending) Answered(ownerID, computerID string, r *mutation.Outcome) bool {
	if r == nil || r.OperationID != p.OperationID || r.WorkspaceID != p.WorkspaceID || r.ComputerGeneration != p.ComputerGeneration || r.Publication != "durable" && r.Publication != "memory_only" {
		return false
	}
	var receipt *mutation.Receipt
	if r.Receipt != nil {
		v := r.Receipt
		if v.Operation != "edit" || v.RelativePath != p.RelativePath || v.BeforeSHA256 == nil || *v.BeforeSHA256 != p.BeforeSHA256 || v.Replacements == 0 {
			return false
		}
		receipt = &mutation.Receipt{
			Operation:    mutation.EditKind,
			RelativePath: v.RelativePath,
			Bytes:        v.Bytes,
			Replacements: v.Replacements,
			BeforeSHA256: v.BeforeSHA256,
			AfterSHA256:  v.AfterSHA256,
		}
	}
	var failure *mutation.Failure
	if r.Failure != nil {
		failure = &mutation.Failure{
			Code:   r.Failure.Code,
			Source: r.Failure.Source,
		}
	}
	// Rehydrate validates phase/receipt/failure shape only. The actual journal
	// request digest is owned by the engine; no digest/effect evidence is minted.
	binding := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: p.OperationID,
			ProfileID:   p.ProfileID,
			OwnerID:     ownerID,
			ComputerID:  computerID,
		},
		WorkspaceID:        p.WorkspaceID,
		ComputerGeneration: p.ComputerGeneration,
		RelativePath:       p.RelativePath,
		RequestDigest:      p.BeforeSHA256,
	}
	_, err := mutation.Rehydrate(binding, mutation.Phase(r.Phase), receipt, failure)
	return err == nil
}
