package folder

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Attempt retains one binding and its answer under the caller's gate. It
// never retains edit text. A lost acknowledgement leaves the original answer
// here even when the journal still has only a prepared record.
type Attempt struct {
	binding     *mutation.Binding
	record      *mutation.State
	publication string
	blocked     error
}

func (a *Attempt) Pending() bool { return a.binding != nil && a.record == nil && a.blocked == nil }

// Begin reserves the only attempt. Only the first call returns no record
// and no error. It still needs a fresh durable claim before execution.
func (a *Attempt) Begin(binding mutation.Binding) (*mutation.State, string, error) {
	if a.binding == nil {
		a.binding = &binding
		return nil, "", nil
	}
	if *a.binding != binding {
		return nil, "", conflict()
	}
	return a.answer()
}

// Finish keeps the first result, including a refusal or uncertain admission.
func (a *Attempt) Finish(record *mutation.State, publication string, err error) (*mutation.State, string, error) {
	if !a.Pending() {
		return nil, "", conflict()
	}
	switch {
	case err != nil:
		a.blocked = copyFailure(err)
	case record == nil || record.Binding() != *a.binding:
		a.blocked = authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store")
	default:
		copy := record.Clone()
		a.record, a.publication = &copy, publication
	}
	return a.answer()
}

func (a *Attempt) answer() (*mutation.State, string, error) {
	if a.Pending() {
		return nil, "", authority.Fail("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
	}
	if a.record == nil {
		return nil, "", copyFailure(a.blocked)
	}
	copy := a.record.Clone()
	return &copy, a.publication, nil
}

func copyFailure(err error) error {
	if failure, ok := err.(*authority.Failure); ok && failure != nil {
		copy := *failure
		return &copy
	}
	return err
}

// Lookup leaves prepared attempts open for a peer completion in the journal.
func (a *Attempt) Lookup() (*mutation.State, string, error) {
	if a.record != nil && a.record.Phase() == mutation.Prepared {
		return nil, "", nil
	}
	return a.answer()
}

// Inspect prefers the sole retained result over disk. A peer can finish
// a prepared write, but only under the exact binding we originally saw.
func (a *Attempt) Inspect(loaded *mutation.State) (*mutation.State, string, error) {
	record, publication, err := a.answer()
	if err != nil || loaded == nil || record != nil && record.Phase() != mutation.Prepared {
		return record, publication, err
	}
	if a.binding != nil && loaded.Binding() != *a.binding {
		return nil, "", conflict()
	}
	return loaded, "durable", nil
}

func conflict() error {
	return authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
}

// Terminal judges the native answer while the requested bytes are still
// available. An uncertain scratch creation keeps its directory evidence.
func Terminal(record mutation.State, op mutation.Operation, receipt *mutation.Receipt, err error) (*mutation.State, error) {
	if err == nil && receipt != nil && receipt.Matches(op) {
		if done, e := record.Complete(*receipt); e == nil {
			return done, nil
		}
	}
	unknown := mutation.NativeFailure("")
	var failure *authority.Failure
	switch {
	case op.Kind() == mutation.ScratchKind && receipt != nil && receipt.Directory != (mutation.DirectoryIdentity{}):
		if receipt.Directory.Valid() {
			unknown.Directory = receipt.Directory
		}
	case errors.As(err, &failure) && failure != nil:
		refusal := mutation.Failure{Code: failure.Code, Source: failure.Source}
		if failure.Source == "native-workspace" {
			refusal = mutation.NativeFailure(failure.Code)
		}
		if failed, e := record.Refuse(refusal); e == nil {
			return failed, nil
		}
	}
	return record.Refuse(unknown)
}
