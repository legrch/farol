package process

import (
	"errors"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
)

// ConnectorFailure maps a connector process operation's error at the
// contract boundary: a process Failure becomes this contract's Failure and
// every other error passes unchanged.
func ConnectorFailure(err error) error {
	var local *processsvc.Failure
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
		return &processsvc.Failure{Code: contract.Code, Unknown: contract.Outcome == "outcome_unknown", NativeRefusalReason: processsvc.NativeRefusalReason(contract.NativeRefusalReason)}
	}
	return err
}

// ConnectorStart maps one connector process Start at the contract boundary.
func ConnectorStart(out *processsvc.StartResult, err error) (*StartResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return Started(out.Response), nil
}

// ConnectorShell maps one connector shell Start at the contract boundary.
func ConnectorShell(out *processsvc.ShellResult, err error) (*StartResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return Started(out.Response), nil
}

// ConnectorRead maps one connector process Read at the contract boundary.
func ConnectorRead(out *processsvc.ReadResult, err error) (*ReadResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return Observed(out.Response), nil
}

// ConnectorCancel maps one connector process Cancel at the contract
// boundary.
func ConnectorCancel(out *processsvc.CancelResult, err error) (*CancelResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return Cancelled(out.Response), nil
}
