// Package profile supplies atomic flags for the operations of one Task lifetime.
package profile

import (
	"sync/atomic"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

type Client struct{}

func New() Client {
	return Client{}
}

func (Client) NewFlag() clientport.ProfileFlag {
	return &atomic.Bool{}
}
