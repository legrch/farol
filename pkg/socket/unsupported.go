//go:build !darwin && !linux

package socket

import (
	"context"

	"github.com/legrch/farol/pkg/envelope"
)

type Listener struct{}

func Listen(_ context.Context, endpoint Endpoint, _ Published, _ map[string]envelope.Method, _ Sessions) (*Listener, error) {
	return nil, endpoint.refusal()
}
func (*Listener) Address() (path, token string) { return "", "" }
func (*Listener) Close(context.Context) error   { return errNoOwner }
func (*Listener) Retire()                       {}
func (*Listener) PublishLaunch(context.Context, []byte) (string, string, error) {
	return "", "", errNoOwner
}
