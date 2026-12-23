//go:build !darwin && !linux

package desktop

import (
	"context"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

type ConnectorListener struct{}

func StartConnector(context.Context, wire.ComputerConnectorBinding, map[string]Method, Sessions) (*ConnectorListener, error) {
	return nil, ErrConnectorUnavailable
}
func (*ConnectorListener) Endpoint() wire.ComputerConnectorEndpoint {
	return wire.ComputerConnectorEndpoint{}
}
func (*ConnectorListener) Close(context.Context) error { return ErrConnectorUnavailable }
func (*ConnectorListener) PublishLaunch(context.Context, []byte) (string, string, error) {
	return "", "", ErrConnectorUnavailable
}
