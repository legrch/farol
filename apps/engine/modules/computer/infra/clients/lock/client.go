// Package lock makes the locks of the calls of a connector and of its
// publications.
package lock

// Client makes each lock new: no two owners share one.
type Client struct{}
