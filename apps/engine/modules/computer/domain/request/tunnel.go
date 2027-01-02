package request

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
	"selectClient": with(func(s connector.Settings, in settings.SavedSelection, now string) (connector.Delta, error) {
		return connector.SelectClient(s, in.Value(), now)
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
	"selectApp": with(func(s connector.Settings, in settings.SavedApp, _ string) (connector.Delta, error) {
		return connector.SelectApp(s, in.Value())
	}),
	"observeRuntime": with(func(s connector.Settings, in settings.SavedObservation, now string) (connector.Delta, error) {
		return connector.ObserveRuntime(s, in.Value(), now)
	}),
	"publishStop": with(connector.PublishStop),
}
