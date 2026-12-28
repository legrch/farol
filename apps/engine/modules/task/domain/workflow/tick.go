package workflow

type Mode uint8

const (
	// Reconnect is observation only. Missing children stay unknown, not eligible.
	Reconnect Mode = iota
	// AdmitNew requires the caller's immutable plan and explicit runtime admission.
	AdmitNew
)
