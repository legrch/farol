package mutation

import "strings"

// Outcome is what the owner's engine answers about one edit, without the
// identity of the directory it was made in.
type Outcome struct {
	OperationID, WorkspaceID string
	ComputerGeneration       uint64
	Phase, Publication       string
	Receipt                  *EffectReceipt
	Failure                  *OutcomeFailure
}

// EffectReceipt is the effect of a completed edit.
type EffectReceipt struct {
	Operation, RelativePath string
	Bytes                   uint64
	Replacements            uint32
	BeforeSHA256            *string
	AfterSHA256             string
}

// OutcomeFailure is why an edit failed or its outcome is unknown.
type OutcomeFailure struct{ Code, Source string }

// ConnectorOutcome is what one connector mutation answers: the outcome, the
// file it names and the original execution it came from.
type ConnectorOutcome struct {
	Outcome
	RelativePath string
	Origin       ConnectorOrigin
}

// OutcomeOf is what record tells under publication. A record that is only
// prepared has an unknown outcome.
func OutcomeOf(record *State, publication string) *Outcome {
	binding := record.Binding()
	out := &Outcome{OperationID: binding.Identity.OperationID, WorkspaceID: binding.WorkspaceID, ComputerGeneration: binding.ComputerGeneration,
		Phase: string(record.Phase()), Publication: publication}
	if receipt := record.Receipt(); receipt != nil {
		out.Receipt = &EffectReceipt{Operation: string(receipt.Operation), RelativePath: receipt.RelativePath, Bytes: receipt.Bytes, Replacements: receipt.Replacements, BeforeSHA256: cloneHash(receipt.BeforeSHA256), AfterSHA256: receipt.AfterSHA256}
	}
	if failure := record.Failure(); failure != nil {
		out.Failure = &OutcomeFailure{Code: failure.Code, Source: failure.Source}
	}
	if record.Phase() == Prepared {
		out.Phase = string(OutcomeUnknown)
		out.Failure = &OutcomeFailure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}
	}
	return out
}

// Clone is a copy that shares nothing with o, nil of none.
func (o *Outcome) Clone() *Outcome {
	if o == nil {
		return nil
	}
	copy := *o
	if o.Receipt != nil {
		v := *o.Receipt
		v.BeforeSHA256 = cloneHash(v.BeforeSHA256)
		copy.Receipt = &v
	}
	if o.Failure != nil {
		v := *o.Failure
		copy.Failure = &v
	}
	return &copy
}

// Asked is the exact original edit an outcome is asked for.
type Asked struct {
	OperationID, WorkspaceID, RelativePath string
	ComputerGeneration                     uint64
}

// Answers reports that o is the exact outcome asked for: the same operation,
// workspace, generation and path, and a receipt or failure that matches its
// phase. A prepared edit has no outcome, and an unknown one is never a failure.
func (o *Outcome) Answers(asked Asked) bool {
	if o == nil || o.OperationID != asked.OperationID || o.WorkspaceID != asked.WorkspaceID || o.ComputerGeneration != asked.ComputerGeneration ||
		o.Publication != "durable" && o.Publication != "memory_only" {
		return false
	}
	switch Phase(o.Phase) {
	case Completed:
		v := o.Receipt
		return v != nil && o.Failure == nil && v.Operation == string(EditKind) && v.RelativePath == asked.RelativePath && v.Bytes <= MaxBytes &&
			v.Replacements >= 1 && v.Replacements <= MaxEdits && v.BeforeSHA256 != nil && SHA256(*v.BeforeSHA256) && SHA256(v.AfterSHA256)
	case Failed, OutcomeUnknown:
		v := o.Failure
		return v != nil && o.Receipt == nil && word(v.Code) && word(v.Source) &&
			(Phase(o.Phase) == OutcomeUnknown) == (v.Code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	}
	return false
}

// Settled reports a durable terminal, the only outcome that lets a record
// retire.
func (o *Outcome) Settled() bool {
	return o != nil && o.Publication == "durable" && (Phase(o.Phase) == Completed || Phase(o.Phase) == Failed)
}

// word reports one line of at most 256 bytes.
func word(v string) bool {
	return v != "" && len(v) <= 256 && !strings.ContainsAny(v, "\x00\r\n")
}
