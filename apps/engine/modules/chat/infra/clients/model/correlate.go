package model

import (
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

func (Client) Correlate(params clientport.CorrelateParams) (clientport.BrowserModel, error) {
	original, err := CaptureBrowser(params.Capture, BrowserSource{
		Approval:    params.Approval,
		Observation: params.Observation,
	}, params.NowMillis)
	if err != nil {
		return nil, err
	}
	return original, nil
}
