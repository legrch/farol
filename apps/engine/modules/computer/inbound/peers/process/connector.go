package process

import (
	"errors"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ConnectorFailure maps a connector process operation's error at the
// contract boundary: a process Failure becomes this contract's Failure and
// every other error passes unchanged.
func ConnectorFailure(err error) error {
	var local *processdomain.Failure
	if errors.As(err, &local) {
		return failure(local)
	}
	return err
}

// ServiceFailure maps this contract's Failure back to the process Failure it
// stands for, for a producer that still answers in contract terms; every
// other error passes unchanged.
func ServiceFailure(err error) error {
	var contract *Failure
	if errors.As(err, &contract) && contract != nil {
		return &processdomain.Failure{Code: contract.Code, Unknown: contract.Outcome == "outcome_unknown", NativeRefusalReason: processdomain.NativeRefusalReason(contract.NativeRefusalReason)}
	}
	return err
}

// What the connector operations' results offer this contract.
type (
	dispatched interface {
		Dispatched() *processsvc.DispatchResult
	}
	windowed interface {
		Window() *processsvc.OutputResult
	}
	stopped interface{ Stopped() *processsvc.StopResult }
)

// ConnectorStart maps one connector process Start at the contract boundary.
func ConnectorStart(out dispatched, err error) (*StartResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return started(out.Dispatched()), nil
}

// ConnectorShell maps one connector shell Start at the contract boundary.
func ConnectorShell(out dispatched, err error) (*StartResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return started(out.Dispatched()), nil
}

// ConnectorRead maps one connector process Read at the contract boundary.
func ConnectorRead(out windowed, err error) (*ReadResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return observed(out.Window()), nil
}

// ConnectorCancel maps one connector process Cancel at the contract
// boundary.
func ConnectorCancel(out stopped, err error) (*CancelResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return cancelled(out.Stopped()), nil
}
