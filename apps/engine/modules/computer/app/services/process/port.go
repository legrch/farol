// Package process owns one selected process operation, not a task lifecycle.
// It has two roots. Service is the engine of ONE selected process: it
// prepares, dispatches, outputs, stops, waits for and captures that one child
// and nothing else, so the engine owns the name Service. Connector is the
// connector process operations of one root (Start, Shell, Read, Cancel,
// Retain, Audit and Drain): it admits each attempt on the root's shared
// operation ledger and gives it its own Service. The two share one package,
// so the engine's verbs differ from the Connector's.
package process

type Gate interface {
	Lock()
	Unlock()
}
