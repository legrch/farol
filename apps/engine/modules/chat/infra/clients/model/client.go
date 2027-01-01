// Package model connects the current Browser application capture to the
// account-scoped model policy. It owns no account, catalogue, grant or executor.
package model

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
