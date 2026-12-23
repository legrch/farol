package policy

import (
	"encoding/json"

	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

type record func(connector.Settings, change) (connector.Delta, error)

// with decodes the input of one connector rule.
func with[T any](rule func(connector.Settings, T, string) (connector.Delta, error)) record {
	return func(state connector.Settings, command change) (connector.Delta, error) {
		var input T
		if strict(command.Input, &input) != nil {
			return connector.Delta{}, errInput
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
	"selectClient": with(connector.SelectClient),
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
	"selectApp": with(func(s connector.Settings, in connector.AppSelection, _ string) (connector.Delta, error) {
		return connector.SelectApp(s, in)
	}),
	"observeRuntime":   with(connector.ObserveRuntime),
	"prepareChallenge": with(connector.PrepareChallenge),
	"attach":           with(connector.Attach),
	"recordPending": with(func(s connector.Settings, in struct {
		RuntimeGeneration string `json:"runtimeGeneration"`
	}, _ string) (connector.Delta, error) {
		return connector.RecordPending(s, in.RuntimeGeneration)
	}),
	"clearPending": with(func(s connector.Settings, in connector.PendingExpectation, _ string) (connector.Delta, error) {
		return connector.ClearPending(s, in)
	}),
	"publishStop": with(connector.PublishStop),
	"capture": with(func(s connector.Settings, _ struct{}, _ string) (connector.Delta, error) {
		return connector.Capture(s)
	}),
	"retain": with(func(s connector.Settings, in struct {
		After json.RawMessage `json:"after"`
	}, _ string) (connector.Delta, error) {
		after, err := written(in.After)
		if err != nil {
			return connector.Delta{}, err
		}
		return connector.Retain(s, after), nil
	}),
	"apply": with(func(s connector.Settings, in struct {
		Next          json.RawMessage `json:"next"`
		ProvenPending bool            `json:"provenPending"`
	}, _ string) (connector.Delta, error) {
		next, err := written(in.Next)
		if err != nil {
			return connector.Delta{}, err
		}
		return connector.Apply(s, next, in.ProvenPending)
	}),
}

// written is the facts a write would leave.
func written(raw json.RawMessage) (connector.Settings, error) {
	var next facts
	if strict(raw, &next) != nil {
		return connector.Settings{}, errInput
	}
	return next.record(), nil
}

// resumed says whether a launch resumes the connector, and which folders are
// checked again before it starts.
type resumed struct {
	Resume bool     `json:"resume"`
	Order  []string `json:"order"`
}

func resume(read facts, raw json.RawMessage) (any, error) {
	var in struct {
		connector.Launch
		TaskRoute   bool   `json:"taskRoute"`
		PendingEdit bool   `json:"pendingEdit"`
		BuildID     string `json:"buildId"`
	}
	if strict(raw, &in) != nil {
		return nil, errInput
	}
	saved := connector.Restorable{Settings: read.record(), TaskRoute: in.TaskRoute, PendingEdit: in.PendingEdit,
		ComputerReachable: read.Step.Reachable, ComputerUnknown: read.Step.OutcomeUnknown}
	answer := resumed{Order: []string{}}
	if connector.ShouldResume(in.Launch, saved) {
		if order, checkable := connector.RenewalOrder(saved.Settings, in.BuildID, in.Checked != nil); checkable {
			answer.Resume, answer.Order = true, order
		}
	}
	return answer, nil
}

// given says whether the saved connection itself could be given back.
type given struct {
	Resumable bool `json:"resumable"`
}

func resumable(read facts, raw json.RawMessage) (any, error) {
	var in struct {
		TaskRoute   bool `json:"taskRoute"`
		PendingEdit bool `json:"pendingEdit"`
	}
	if strict(raw, &in) != nil {
		return nil, errInput
	}
	return given{connector.Resumable(connector.Restorable{Settings: read.record(),
		TaskRoute: in.TaskRoute, PendingEdit: in.PendingEdit})}, nil
}
