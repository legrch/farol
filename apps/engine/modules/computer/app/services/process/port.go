// Package process owns one selected process operation, not a task lifecycle.
// It has two roots. Service is the engine of ONE selected process: it
// prepares, dispatches, outputs, stops, waits for and captures that one child
// and nothing else, so the engine owns the name Service. Connector is the
// connector process operations of one root (Start, Shell, Read, Cancel,
// Retain, Audit and Drain): it admits each attempt on the root's shared
// operation ledger and gives it its own Service. The two share one package,
// so the engine's verbs differ from the Connector's.
package process

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// The launch types live in the launch ports and the domain; these names stay for
// the process owners and the content-pinned producers that use them.
type (
	Execution    = capability.Execution
	Seal         = processdomain.Seal
	Observation  = processdomain.Observation
	CancelStatus = processdomain.CancelStatus
	Invocation   = processdomain.Invocation
	policyBound  = client.PolicyBound
)

type Gate interface {
	Lock()
	Unlock()
}

// The reservation of a launch belongs to the journal port, which the repository
// that publishes it shares.
type Reservation = repo.ProcessReservation
