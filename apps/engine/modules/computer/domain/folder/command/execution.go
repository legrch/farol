package command

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Execution keeps the original scope and the one terminal capture under the
// ledger gate. An attempted publication without its acknowledgement stays
// uncertain even if the journal contains the output.
type Execution struct {
	Origin      process.ConnectorScope
	Result      *process.Completion
	Attempted   bool
	Publication string
}

// Original also applies after the published bytes have left memory.
func (e Execution) Original(operation string) bool {
	return e.Result != nil && e.Result.Scope == e.Origin && e.Result.Intent.OperationID == operation
}

func (e Execution) Unacknowledged() bool {
	return e.Attempted && e.Publication == ""
}

// Capture takes a private copy before the one publication attempt.
func (e *Execution) Capture(operation string, result process.Completion) bool {
	if e.Attempted || !result.Valid() || result.Scope != e.Origin || result.Intent.OperationID != operation {
		return false
	}
	copy := result.Clone()
	e.Result, e.Attempted = &copy, true
	return true
}

// Acknowledge accepts only the journal's successful publication digest.
// Acknowledgement alone says nothing about input or process group cleanup.
func (e *Execution) Acknowledge(publication string) bool {
	if !e.Unacknowledged() || e.Result == nil || !digest.Valid(publication) {
		return false
	}
	e.Publication = publication
	return true
}
