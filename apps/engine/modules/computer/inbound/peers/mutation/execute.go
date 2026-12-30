package mutation

import rules "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"

type Receipt struct {
	Operation, RelativePath string
	Bytes                   uint64
	Replacements            uint32
	BeforeSHA256            *string
	AfterSHA256             string
}
type OutcomeFailure struct{ Code, Source, Retry string }

// boundary is an engine's error as this contract hands it over.
func boundary(err error) error {
	code, source := rules.Disclosed(err)
	return &Failure{Code: code, Source: source, Retry: "never"}
}

// ProcessRetirement reports a failed process drain on the shared operation
// ledger. A missing terminal record cannot authorize a second attempt.
func ProcessRetirement() error { return boundary(nil) }
