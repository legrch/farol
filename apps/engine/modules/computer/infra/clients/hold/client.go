// Package hold lets go of a held admission once the connection that owns it ends.
package hold

// Client registers what is to be released when a connection ends.
type Client struct{}
