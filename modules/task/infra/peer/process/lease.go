package process

import (
	computer "github.com/legrch/farol/modules/computer/contracts/process"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Contract is Computer's published process contract, named for the Task code
// that holds one without importing Computer.
type Contract = computer.Contract

// Lease is the one Computer execution that composition admitted for a selected
// operation, as Task sees it: the correlation to check and the published process
// contract over that SAME execution. It grants nothing by itself.
type Lease struct {
	Scope       task.AdmissionBinding
	AuthorityID string
	Open        func() (*computer.Contract, error)
}

// Open adapts the published contract of one admitted lease to its exact selection.
func Open(lease Lease, s Selection) (*Client, error) {
	if lease.Open == nil {
		return nil, task.ErrUnavailable
	}
	contract, err := lease.Open()
	if err != nil {
		return nil, err
	}
	return New(contract, s)
}
