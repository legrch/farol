package request

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type record func(connector.Settings, change) (connector.Delta, error)

// with decodes the input of one connector rule.
func with[T any](rule func(connector.Settings, T, string) (connector.Delta, error)) record {
	return func(state connector.Settings, command change) (connector.Delta, error) {
		var input T
		if strict(command.Input, &input) != nil {
			return connector.Delta{}, domain.ErrPolicyInput
		}
		return rule(state, input, command.Now)
	}
}

type tunnel struct {
	TunnelID   string  `json:"tunnelId"`
	Generation uint64  `json:"generation"`
	Revision   *uint64 `json:"revision"`
}

// records are the connector rules by the name a command gives them.
var records = map[string]record{
	"selectClient": with(func(s connector.Settings, in clientSelection, now string) (connector.Delta, error) {
		return connector.SelectClient(s, connector.ClientSelection(in), now)
	}),
	"selectTunnel": with(func(s connector.Settings, in tunnel, _ string) (connector.Delta, error) {
		return connector.SelectTunnel(s, in.TunnelID)
	}),
	"recordCredential": with(func(s connector.Settings, in struct {
		Credential connector.Credential `json:"credential"`
	}, _ string) (connector.Delta, error) {
		return connector.RecordCredential(s, in.Credential)
	}),
	"beginCredential": with(func(s connector.Settings, _ struct{}, _ string) (connector.Delta, error) {
		return connector.BeginCredential(s)
	}),
	"completeCredential": with(func(s connector.Settings, in tunnel, _ string) (connector.Delta, error) {
		return connector.CompleteCredential(s, in.TunnelID, in.Generation, in.Revision)
	}),
	"releaseCredential": with(func(s connector.Settings, in struct {
		Generation uint64 `json:"generation"`
		Revision   uint64 `json:"revision"`
	}, _ string) (connector.Delta, error) {
		return connector.ReleaseCredential(s, in.Generation, in.Revision)
	}),
	"selectApp": with(func(s connector.Settings, in appSelection, _ string) (connector.Delta, error) {
		return connector.SelectApp(s, connector.AppSelection(in))
	}),
	"observeRuntime": with(func(s connector.Settings, in observation, now string) (connector.Delta, error) {
		return connector.ObserveRuntime(s, connector.RuntimeObservation(in), now)
	}),
	"publishStop": with(connector.PublishStop),
}
