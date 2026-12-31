// Package model connects the current Browser application capture to the
// account-scoped model policy. It owns no account, catalogue, grant or executor.
package model

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid Code = "CHAT_MODEL_RUNTIME_INVALID"
	Changed Code = "CHAT_MODEL_RUNTIME_CHANGED"
)

// Client is CaptureBrowser behind the application's browser model port.
type Client struct{}

func (Client) Correlate(capture selection.Capture, granted account.Approval, observation approval.AccountObservation, nowMillis uint64) (client.BrowserModel, error) {
	original, err := CaptureBrowser(capture, BrowserSource{Approval: granted, Observation: observation}, nowMillis)
	if err != nil {
		return nil, err
	}
	return original, nil
}
