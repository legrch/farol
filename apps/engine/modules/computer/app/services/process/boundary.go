package process

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// engine maps one engine call's error as the process contract does, as a
// process Failure: an authority refusal keeps its closed code as a refusal.
func engine(err error) error {
	if denied, ok := Boundary(err).(*authority.Failure); ok {
		return &process.Failure{Code: denied.Code}
	}
	return Boundary(err)
}

func refuse(code string) error { return &process.Failure{Code: code} }

func uncertain() error { return &process.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true} }

// Boundary maps an error of one engine call exactly as the process contract
// does: a process Failure and an authority refusal with a closed code keep
// their meaning, and anything else is an unknown, unavailable process.
func Boundary(err error) error {
	var local *process.Failure
	var native *authority.Failure
	if errors.As(err, &local) {
		return local
	}
	if errors.As(err, &native) && validCode(native.Code) {
		return native
	}
	return &process.Failure{Code: "PROCESS_UNAVAILABLE", Unknown: true}
}

// validCode accepts a closed public code: upper-case letters, then letters,
// digits and underscores, at most 120 bytes.
func validCode(value string) bool {
	if len(value) < 1 || len(value) > 120 {
		return false
	}
	for i, ch := range value {
		if !(ch >= 'A' && ch <= 'Z' || i > 0 && (ch >= '0' && ch <= '9' || ch == '_')) {
			return false
		}
	}
	return true
}
