package journal

import (
	"errors"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// Preserve original native/admission causes for classification without exposing
// filesystem paths or private diagnostics in the repository's public error text.
type failure struct {
	code  release.JournalCode
	cause error
}

func (f *failure) Error() string {
	if f == nil {
		return release.JournalUnavailable.Error()
	}
	return f.code.Error()
}

func (f *failure) Unwrap() []error {
	if f == nil {
		return nil
	}
	return []error{f.code, f.cause}
}

func journalFailure(code release.JournalCode, causes ...error) error {
	return &failure{code: code, cause: errors.Join(causes...)}
}
