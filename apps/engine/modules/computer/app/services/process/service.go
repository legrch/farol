// Package process holds the connector process operations of one root (Start,
// Shell, Read, Cancel, Retain, Audit and Drain): Connector admits each attempt
// on the root's shared operation ledger and gives it its own command of the
// process engine, which it reaches through a port.
package process

import (
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

const windowBytes = processdomain.WindowBytes

func identifier(v string) bool { return processdomain.Identifier(v) }

func refuse(code string) error { return &processdomain.Failure{Code: code} }

func uncertain() error { return &processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true} }
