package container

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func hasCode(err error, code string) bool {
	if f, ok := err.(*authority.Failure); ok && f.Code == code {
		return true
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		for _, cause := range wrapped.Unwrap() {
			if hasCode(cause, code) {
				return true
			}
		}
	case interface{ Unwrap() error }:
		return hasCode(wrapped.Unwrap(), code)
	}
	return false
}
