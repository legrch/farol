// Package selftest holds the facts of one self-test of a connected folder: what
// its effects on the scratch fixture answered, what its history lists and what
// its report says.
package selftest

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Scratch is the ordinary owner engine's answer for one scratch: its
// operation, workspace and generation, phase and publication, whether it has a
// receipt with the receipt's directory, its binding, and the code of its
// recorded failure, empty when it has none.
type Scratch struct {
	OperationID, WorkspaceID string
	ComputerGeneration       uint64
	Phase, Publication       string
	Receipt                  bool
	Directory                mutation.DirectoryIdentity
	Scratch                  mutation.ScratchBinding
	FailureCode              string
}

// Removal is the ordinary owner engine's answer for one removal of a
// scratch.
type Removal struct{ Phase, Publication, FailureCode string }

// Outcome is the durable outcome of one self-test effect on a
// scratch fixture: its operation, phase, publication and path, whether it
// has a receipt with the receipt's kind and after digest, and the code of
// its recorded failure, empty when it has none.
type Outcome struct {
	OperationID, Phase, Publication string
	RelativePath                    string
	Receipt                         bool
	ReceiptKind                     string
	AfterSHA256                     string
	FailureCode                     string
}

type HistoryEntry struct {
	Binding mutation.SelfTestBinding
	Phase   mutation.Phase
}

type MarkerHistoryEntry struct {
	Binding mutation.SelfTestBinding
	Phase   mutation.SelfTestMarkerPhase
}

// Step is a bounded observation of one original attempt. A step may report
// failure or unknown, but never creates a replacement attempt.
type Step struct {
	Name, Status, Code, Operation              string
	Handle, CancelOperation, DescendantCleanup string
}

// Report is a plan's status and the steps it observed, in order.
type Report struct {
	Status string
	Steps  []Step
}

// Copy returns r with its own steps, so neither aliases the other.
func (r Report) Copy() Report {
	out := r
	out.Steps = append([]Step(nil), r.Steps...)
	return out
}

// Add records an observed step and says whether the plan goes on: only after a
// pass. A known failure fails the report; anything else leaves its status.
func (r *Report) Add(step Step) bool {
	r.Steps = append(r.Steps, step)
	if step.Status == "pass" {
		return true
	}
	if step.Status == "fail" {
		r.Status = "fail"
	}
	return false
}

// Skip records checks a known failure left behind, under their identities.
func (r *Report) Skip(checks []Step) {
	for _, skipped := range checks {
		skipped.Status = "not_tested"
		r.Steps = append(r.Steps, skipped)
	}
}

// Cleaned records the cleanup that follows a known failure. One that is unknown
// makes the whole report unknown.
func (r *Report) Cleaned(cleanup Step) {
	r.Steps = append(r.Steps, cleanup)
	if cleanup.Status == "unknown" {
		r.Status = "unknown"
	}
}

// Limit ends a plan whose every step passed, naming what it did not exercise:
// the workspace reads, or else the directory search, and always Git and hooks.
// A green subset is not a full diagnostic pass.
func (r *Report) Limit(reads, directory bool) {
	if !reads {
		r.Steps = append(r.Steps, Step{Name: "workspace reads", Status: "not_tested"})
	} else if !directory {
		r.Steps = append(r.Steps, Step{Name: "directory search", Status: "not_tested"})
	}
	r.Steps = append(r.Steps, Step{Name: "git and hooks", Status: "not_tested"})
	r.Status = "partial"
}

// ReportOf is the report a terminal durable parent discloses; a missing or
// Prepared parent, or one without a result, is unknown.
func ReportOf(record *mutation.SelfTestState) Report {
	out := Report{Status: "unknown"}
	if record == nil || record.Phase() == mutation.Prepared {
		return out
	}
	result := record.Result()
	if result == nil {
		return out
	}
	out.Status = result.Status
	if result.Status == "failed" {
		out.Status = "fail"
	}
	for _, step := range result.Steps {
		out.Steps = append(out.Steps, Step{Name: step.Name, Status: step.Status, Code: step.Code, Operation: step.Operation, Handle: step.Handle, CancelOperation: step.CancelOperation, DescendantCleanup: step.DescendantCleanup})
	}
	return out
}

// Terminal is the durable parent of binding that records r: a partial report
// completes it, a failed one fails it, and any other leaves its outcome
// unknown.
func (r Report) Terminal(binding mutation.SelfTestBinding) (*mutation.SelfTestState, error) {
	result := mutation.SelfTestResult{Status: r.Status, Steps: make([]mutation.SelfTestStep, 0, len(r.Steps))}
	phase := mutation.OutcomeUnknown
	if r.Status == "partial" {
		phase = mutation.Completed
	}
	if r.Status == "fail" {
		phase, result.Status = mutation.Failed, "failed"
	}
	for _, step := range r.Steps {
		result.Steps = append(result.Steps, mutation.SelfTestStep{Name: step.Name, Status: step.Status, Code: step.Code, Operation: step.Operation, Handle: step.Handle, CancelOperation: step.CancelOperation, DescendantCleanup: step.DescendantCleanup})
	}
	return mutation.RestoreSelfTest(binding, phase, &result)
}
