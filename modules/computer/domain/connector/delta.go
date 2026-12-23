package connector

import "encoding/json"

// Next is the new value of a field that may be empty. A nil Value clears it;
// the writer removes a field the file omits when empty.
type Next[T any] struct{ Value *T }

// MarshalJSON writes the new value itself, null when the field is cleared.
func (n Next[T]) MarshalJSON() ([]byte, error) { return json.Marshal(n.Value) }

// ConnectorDelta holds the connector fields that change. A nil field keeps the
// saved value.
type ConnectorDelta struct {
	Generation             *uint64             `json:"generation,omitempty"`
	TunnelID               *Next[string]       `json:"tunnelId,omitempty"`
	TunnelClient           *Next[TunnelClient] `json:"tunnelClient,omitempty"`
	Credential             *Credential         `json:"credential,omitempty"`
	ChatGPTApp             *Next[AppSelection] `json:"chatgptApp,omitempty"`
	AppVerificationPending *Next[bool]         `json:"appVerificationPending,omitempty"`
	Runtime                *Next[Runtime]      `json:"runtime,omitempty"`
	Challenge              *Next[Challenge]    `json:"challenge,omitempty"`
	Attachment             *Next[Attachment]   `json:"attachment,omitempty"`
	LastVerifiedAttachment *Next[Attachment]   `json:"lastVerifiedAttachment,omitempty"`
}

// Delta is the new value of the fields a rule changes. The Connect step is one
// value and is replaced whole. The zero Delta is "unchanged".
type Delta struct {
	Revision  *uint64         `json:"revision,omitempty"`
	Connector *ConnectorDelta `json:"connector,omitempty"`
	Connect   *Readiness      `json:"connect,omitempty"`
}

// Unchanged reports that nothing is to be written.
func (d Delta) Unchanged() bool { return d == Delta{} }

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
	connector.AppVerificationPending = next(is.AppVerificationPending,
		same(was.AppVerificationPending, is.AppVerificationPending))
	connector.Runtime = next(is.Runtime, same(was.Runtime, is.Runtime))
	connector.Challenge = next(is.Challenge, same(was.Challenge, is.Challenge))
	connector.Attachment = next(is.Attachment, sameAttachment(was.Attachment, is.Attachment))
	connector.LastVerifiedAttachment = next(is.LastVerifiedAttachment,
		sameAttachment(was.LastVerifiedAttachment, is.LastVerifiedAttachment))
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

// The values below hold an optional value of their own, so it is compared apart
// and every other field together.

func sameAttachment(a, b *Attachment) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.WorkspaceID, y.WorkspaceID = nil, nil
	return x == y && same(a.WorkspaceID, b.WorkspaceID)
}

func sameVerification(a, b *Verification) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.WorkspaceID, y.WorkspaceID = nil, nil
	return x == y && same(a.WorkspaceID, b.WorkspaceID)
}

func sameReadiness(a, b Readiness) bool {
	x, y := a, b
	x.Verified, y.Verified = nil, nil
	x.NeedsAction, y.NeedsAction = nil, nil
	x.Unavailable, y.Unavailable = nil, nil
	return x == y && sameVerification(a.Verified, b.Verified) &&
		same(a.NeedsAction, b.NeedsAction) && same(a.Unavailable, b.Unavailable)
}
