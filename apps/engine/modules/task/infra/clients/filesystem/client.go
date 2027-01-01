//go:build unix

// Package filesystem reads local paths and executable files. It writes and
// runs nothing.
package filesystem

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

var _ client.Executables = Client{}

// Client is the local filesystem.
type Client struct{}
