package peer

import "context"

// Connection is Computer's running connection and the ChatGPT app chosen for it.
// It is compared whole and never read apart from the app: two equal ones are one
// connection.
type Connection struct {
	App                 string
	Runtime             string
	Connector, Computer uint64
}

// Connections is what the owner of a check asks of Computer. Asking sends and
// records nothing. Where the connection cannot carry a check the failure is of kind
// failure.Refused, and its code is the first cause.
type Connections interface {
	Current(context.Context) (Connection, error)
}
