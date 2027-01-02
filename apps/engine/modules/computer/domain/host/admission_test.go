package host

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestTheFactsNameOnlyWhatWasTold(t *testing.T) {
	carried := &tunnel.Executable{
		Path:   "/client",
		SHA256: "digest",
	}
	for name, row := range map[string]struct {
		facts   Facts
		shipped *tunnel.Executable
		runtime string
		home    string
		temp    string
		known   bool
	}{
		"careful":    {facts: Careful()},
		"one folder": {facts: Facts{Told: &Resources{Home: "/home"}}},
		"named": {Facts{Told: &Resources{
			Home:    "/home",
			Temp:    "/temp",
			Client:  carried,
			Runtime: "installed",
		}},
			carried, "installed", "/home", "/temp", true},
	} {
		home, temp, known := row.facts.Directories()
		if row.facts.Shipped() != row.shipped || row.facts.Runtime() != row.runtime || home != row.home || temp != row.temp || known != row.known {
			t.Fatal(name, row.facts.Shipped(), row.facts.Runtime(), home, temp, known)
		}
	}
}

func TestTheCarefulAnswerAdmitsNothing(t *testing.T) {
	if got := Careful(); got != (Facts{
		Closed:      true,
		Configuring: true,
		Task:        true,
	}) {
		t.Fatalf("%+v", got)
	}
}
