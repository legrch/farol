package model

import (
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func (Client) Correlate(capture selection.Capture, granted account.Approval, observation approval.AccountObservation, nowMillis uint64) (clientport.BrowserModel, error) {
	original, err := CaptureBrowser(capture, BrowserSource{
		Approval:    granted,
		Observation: observation,
	}, nowMillis)
	if err != nil {
		return nil, err
	}
	return original, nil
}
