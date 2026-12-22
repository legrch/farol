package boot

import (
	computerport "github.com/legrch/farol/modules/computer/app/port"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
)

// These are existing Computer ports selected by trusted Root. Neither a relay
// request nor a Task process reservation can select the mutation journal/adapter.
// Production qualification remains the concrete runtime composition's duty.
type computerMutationDependencies struct {
	repository computerport.MutationRepository
	native     computerport.MutableWorkspace
	digester   computerport.MutationDigester
}

func mutationInvalid() error {
	return &mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}
}
