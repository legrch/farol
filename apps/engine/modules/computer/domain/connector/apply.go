package connector

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Apply settles a connector write the way the Settings writer commits it: live
// records the write left stale are withdrawn, and a write that would erase an
// unknown outcome is refused. proven is true only for a settlement that proved
// the cause of the unknown flag.
func Apply(before, next Settings, proven bool) (Delta, error) {
	after := invalidate(next)
	if after.Revision == before.Revision && !diff(next, after).Unchanged() {
		after.Revision++
	}
	if erasesUnknown(before, after, proven) {
		return Delta{}, domain.ErrConnectorUnknown
	}
	return diff(before, after), nil
}

func erasesUnknown(before, after Settings, proven bool) bool {
	changed := !same(before.Connector.Runtime, after.Connector.Runtime)
	cleared := before.Connect.OutcomeUnknown && !after.Connect.OutcomeUnknown
	if before.Connector.runtimeUnknown() && (changed || cleared) {
		return true
	}
	return before.Connect.OutcomeUnknown && (changed || cleared && !proven)
}

// Next is the new value of a field that may be empty. A nil Value clears it;
// the writer removes a field the file omits when empty.
type Next[T any] struct {
	Value *T
}

// MarshalJSON writes the new value itself, null when the field is cleared.
func (n Next[T]) MarshalJSON() ([]byte, error) {
	return json.Marshal(n.Value)
}

// ConnectorDelta holds the connector fields that change. A nil field keeps the
// saved value.
type ConnectorDelta struct {
	Generation   *uint64             `json:"generation,omitempty"`
	TunnelID     *Next[string]       `json:"tunnelId,omitempty"`
	TunnelClient *Next[TunnelClient] `json:"tunnelClient,omitempty"`
	Credential   *Credential         `json:"credential,omitempty"`
	ChatGPTApp   *Next[AppSelection] `json:"chatgptApp,omitempty"`
	Runtime      *Next[Runtime]      `json:"runtime,omitempty"`
	Confirmation *Next[Confirmation] `json:"confirmed,omitempty"`
}

// Delta is the new value of the fields a rule changes. The Connect step is one
// value and is replaced whole. The zero Delta is "unchanged".
type Delta struct {
	Revision  *uint64         `json:"revision,omitempty"`
	Connector *ConnectorDelta `json:"connector,omitempty"`
	Connect   *Readiness      `json:"connect,omitempty"`
}

// Unchanged reports that nothing is to be written.
func (d Delta) Unchanged() bool {
	return d == Delta{}
}

// diff names what differs between two values of the settings facts. The rules
// never change the Computer facts.
func diff(before, after Settings) Delta {
	var delta Delta
	if before.Revision != after.Revision {
		delta.Revision = &after.Revision
	}
	if !sameReadiness(before.Connect, after.Connect) {
		delta.Connect = &after.Connect
	}
	was, is := before.Connector, after.Connector
	var connector ConnectorDelta
	if was.Generation != is.Generation {
		connector.Generation = &is.Generation
	}
	connector.TunnelID = next(is.TunnelID, same(was.TunnelID, is.TunnelID))
	connector.TunnelClient = next(is.TunnelClient, same(was.TunnelClient, is.TunnelClient))
	if was.Credential != is.Credential {
		connector.Credential = &is.Credential
	}
	connector.ChatGPTApp = next(is.ChatGPTApp, same(was.ChatGPTApp, is.ChatGPTApp))
	connector.Runtime = next(is.Runtime, same(was.Runtime, is.Runtime))
	connector.Confirmation = next(is.Confirmation, same(was.Confirmation, is.Confirmation))
	if connector != (ConnectorDelta{}) {
		delta.Connector = &connector
	}
	return delta
}

func next[T any](after *T, unchanged bool) *Next[T] {
	if unchanged {
		return nil
	}
	return &Next[T]{Value: after}
}

// same compares optional values, not their addresses.
func same[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// sameReadiness compares the optional texts by value and every other field
// together.
func sameReadiness(a, b Readiness) bool {
	x, y := a, b
	x.NeedsAction, y.NeedsAction = nil, nil
	x.Unavailable, y.Unavailable = nil, nil
	return x == y && same(a.NeedsAction, b.NeedsAction) && same(a.Unavailable, b.Unavailable)
}

// invalidate withdraws live records that no longer match the connector or the
// Computer generation, an unknown runtime among them. So it is a step of Apply,
// which refuses that loss, and never a rule of its own.
func invalidate(settings Settings) Settings {
	connector := settings.Connector
	runtime := connector.Runtime
	if runtime == nil || runtime.ConnectorGeneration == connector.Generation &&
		runtime.ComputerGeneration == settings.Computer.Generation {
		return settings
	}
	next := settings
	next.Connector = withdrawn(connector)
	next.Connector.Generation++
	next.Connector = carried(connector, next.Connector)
	next.Connect = pendingReadiness(settings.Connect, next.Connector,
		"Restart the connector after changing Computer authority.")
	return next
}

// Invalidate is what a write of settings must withdraw: live records the
// Computer or connector generation left behind.
func Invalidate(settings Settings) Delta {
	return diff(settings, invalidate(settings))
}

// Pending is the Connect step a saved runtime is left with when it moves to
// another generation without its live proofs.
func Pending(settings Settings) Readiness {
	return pendingReadiness(settings.Connect, settings.Connector, "")
}
