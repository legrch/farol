package mutation

import (
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
)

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
	code, source := app.Disclosed(err)
	return &Failure{Code: code, Source: source, Retry: "never"}
}
