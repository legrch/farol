package audit

// entryBytes caps a terminal record, its excerpts included.
const entryBytes = 12 * 1024

// Fact is how one process ended, as its owner observed it.
type Fact struct {
	OperationID, BuildID, RuntimeID string
	ExitCode                        *uint32
	ExitSignal                      uint32
	Facts                           Facts
	// Details is nil where the owner gave none; Damaged marks a block it gave
	// that the log cannot read.
	Details *Details
	Damaged bool
}

// Admissible reports that a fact is complete, bound to the reference and fully
// settled.
func Admissible(reference Reference, fact Fact) bool {
	if !identPattern.MatchString(reference.OperationID) || reference.Owner != "computer.process" || reference.OperationID != fact.OperationID ||
		reference.BuildID != fact.BuildID || reference.RuntimeID != fact.RuntimeID || !fact.Facts.RootWaited || !fact.Facts.OutputDrained ||
		fact.Facts.GroupCleanup == "pending" || fact.Facts.DescendantCleanup == "pending" || fact.Damaged {
		return false
	}
	if fact.ExitCode != nil {
		return *fact.ExitCode <= 255 && fact.ExitSignal == 0
	}
	return fact.ExitSignal >= 1 && fact.ExitSignal <= 128
}

// Process names one process across the builds and runtimes of the log.
type Process struct{ BuildID, RuntimeID, OperationID string }

// Named is the process a reference or a fact is about.
func Named(buildID, runtimeID, operationID string) Process {
	return Process{BuildID: buildID, RuntimeID: runtimeID, OperationID: operationID}
}

// About reports that a stored entry belongs to the process of fact.
func About(entry Entry, fact Fact) bool {
	if entry.Execution == nil || entry.OperationRef == nil {
		return false
	}
	ref := entry.OperationRef
	return ref.Owner == "computer.process" && ref.OperationID == fact.OperationID && ref.BuildID == fact.BuildID && ref.RuntimeID == fact.RuntimeID
}

// Ended is how the process of fact ended.
func Ended(fact Fact) Exit {
	if fact.ExitCode != nil {
		return Exit{Kind: "code", Value: int64(*fact.ExitCode)}
	}
	return Exit{Kind: "signal", Value: int64(fact.ExitSignal)}
}

// Repeat compares a stored observation with a new one of the same process: the
// same exit and facts are a duplicate, anything else a conflict.
func Repeat(prior Entry, fact Fact) string {
	if prior.Execution != nil && prior.Exit != nil && prior.ExecutionFacts != nil && *prior.Exit == Ended(fact) && *prior.ExecutionFacts == fact.Facts {
		return "duplicate"
	}
	return "conflict"
}

// Terminal is the entry of one settled process, its excerpts withheld when the
// record would pass the cap. It reports false when it cannot fit even then.
func Terminal(id string, at int64, reference Reference, fact Fact) (Entry, bool) {
	reference.Binding = "accepted"
	exit, facts := Ended(fact), fact.Facts
	entry := Entry{ID: id, At: at, Source: "ChatGPT", Kind: "computer.process.terminal", Outcome: "done",
		Execution: &Execution{Schema: "farol.operation/2", OperationRef: &reference, Exit: &exit, ExecutionFacts: &facts, AuditDetails: fact.Details}}
	if len(Line(entry)) > entryBytes && fact.Details != nil {
		reason := "entry_limit"
		withheld := func(value Excerpt) Excerpt {
			if value.State == "filtered" || value.State == "filtered-truncated" {
				return Excerpt{State: "withheld", Reason: &reason}
			}
			return value
		}
		entry.AuditDetails = &Details{Command: withheld(fact.Details.Command), Stdout: withheld(fact.Details.Stdout), Stderr: withheld(fact.Details.Stderr)}
	}
	return entry, len(Line(entry)) <= entryBytes
}
