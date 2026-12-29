package operation

import (
	"errors"
	"testing"
)

func TestNewRequiresEveryPort(t *testing.T) {
	full := Dependencies{Gate: &probeGate{}, Revoked: func() bool { return false }, Valid: func(string) bool { return true }, Unavailable: func() error { return errUnavailable }}
	for name, d := range map[string]Dependencies{
		"gate":        {Revoked: full.Revoked, Valid: full.Valid, Unavailable: full.Unavailable},
		"revoked":     {Gate: full.Gate, Valid: full.Valid, Unavailable: full.Unavailable},
		"valid":       {Gate: full.Gate, Revoked: full.Revoked, Unavailable: full.Unavailable},
		"unavailable": {Gate: full.Gate, Revoked: full.Revoked, Valid: full.Valid},
	} {
		if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
			t.Fatal(name, err)
		}
	}
	if s, err := New(full); err != nil || s == nil {
		t.Fatal(err)
	}
}
