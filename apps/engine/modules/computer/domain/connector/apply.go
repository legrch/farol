package connector

import (
	"encoding/json"
	"slices"
)

// Apply settles a connector write the way the Settings writer commits it: live
// records the write left stale are withdrawn, a saved attachment it would
// destroy is kept, and a write that would erase an unknown outcome is refused.
// provenPending is true only for a settlement that proved the cause of the
// unknown flag.
func Apply(before, next Settings, provenPending bool) (Delta, error) {
	after := retain(before, invalidate(next))
	if after.Revision == before.Revision && !diff(next, after).Unchanged() {
		after.Revision++
	}
	if erasesUnknown(before, after, provenPending) {
		return Delta{}, RefusedUnknown
	}
	return diff(before, after), nil
}

func erasesUnknown(before, after Settings, provenPending bool) bool {
	changed := !same(before.Connector.Runtime, after.Connector.Runtime)
	cleared := before.Connect.OutcomeUnknown && !after.Connect.OutcomeUnknown
	if before.Connector.runtimeUnknown() && (changed || cleared) {
		return true
	}
	// A pending app check is independent of the local connector lifecycle, so
	// the runtime may move under it while the check stays pending.
	held := before.Connector.AppPending() && after.Connector.AppPending()
	return before.Connect.OutcomeUnknown && (changed && !held || cleared && !provenPending)
}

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

// invalidate withdraws live records that no longer match the connector or the
// Computer generation, an unknown runtime among them. So it is a step of Apply,
// which refuses that loss, and never a rule of its own.
func invalidate(settings Settings) Settings {
	connector := settings.Connector
	runtime, challenge, attachment := connector.Runtime, connector.Challenge, connector.Attachment
	computer := settings.Computer.Generation
	runtimeCurrent := runtime == nil ||
		runtime.ConnectorGeneration == connector.Generation && runtime.ComputerGeneration == computer
	challengeCurrent := challenge == nil ||
		runtime != nil && runtime.State == RuntimeReady &&
			challenge.RuntimeGeneration == runtime.RuntimeGeneration &&
			challenge.ComputerGeneration == computer &&
			challenge.BuildID == runtime.BuildID
	attachmentCurrent := attachment == nil ||
		runtime != nil && runtime.State == RuntimeReady &&
			attachment.ConnectorGeneration == connector.Generation &&
			attachment.RuntimeGeneration == runtime.RuntimeGeneration &&
			attachment.ComputerGeneration == computer &&
			attachment.BuildID == runtime.BuildID &&
			connector.TunnelID != nil && attachment.TunnelID == *connector.TunnelID
	if runtimeCurrent && challengeCurrent && attachmentCurrent {
		return settings
	}
	next := settings
	next.Connector = withdrawn(connector)
	next.Connector.Generation++
	next.Connect = pendingReadiness(settings.Connect, next.Connector,
		"Restart the connector after changing Computer authority.")
	return next
}

// selects reports whether expected is the workspace a connection is for: nil
// only when no folder is configured, and otherwise the folder of the current
// Computer verification. Unverified folders select nothing, not even nil.
func (c Computer) selects(expected *string) bool {
	if len(c.Workspaces) == 0 {
		return expected == nil
	}
	verified := c.Verification
	return expected != nil && verified != nil && verified.ConfigRevision == c.Generation &&
		verified.WorkspaceID != nil && *verified.WorkspaceID == *expected &&
		slices.ContainsFunc(c.Workspaces, func(w Workspace) bool { return w.WorkspaceID == *expected })
}

// Invalidate is what a write of settings must withdraw: live records the
// Computer or connector generation left behind.
func Invalidate(settings Settings) Delta { return diff(settings, invalidate(settings)) }

// Pending is the Connect step a saved runtime is left with when it moves to
// another generation without its live proofs.
func Pending(settings Settings) Readiness {
	return pendingReadiness(settings.Connect, settings.Connector, "")
}

// A verified attachment is the only proof some older profiles hold. It is kept
// as the last verified one when a write clears the live field.

// Capture saves a still valid live attachment as the last verified one.
func Capture(settings Settings) (Delta, error) {
	attachment := capturable(settings)
	if attachment == nil {
		return Delta{}, nil
	}
	next := settings
	next.Revision++
	next.Connector.LastVerifiedAttachment = attachment
	return Apply(settings, next, false)
}

// Retain names what a write from before to after must also keep.
func Retain(before, after Settings) Delta { return diff(after, retain(before, after)) }

// capturable is the live attachment when every record it names still agrees,
// and no last verified proof exists yet.
func capturable(settings Settings) *Attachment {
	connector := settings.Connector
	attachment, runtime, verified := connector.Attachment, connector.Runtime, settings.Connect.Verified
	if connector.LastVerifiedAttachment != nil || attachment == nil ||
		runtime == nil || runtime.State != RuntimeReady ||
		connector.TunnelID == nil || *connector.TunnelID != attachment.TunnelID ||
		connector.Generation != attachment.ConnectorGeneration ||
		runtime.RuntimeGeneration != attachment.RuntimeGeneration ||
		runtime.BuildID != attachment.BuildID ||
		runtime.ComputerGeneration != attachment.ComputerGeneration ||
		settings.Computer.Generation != attachment.ComputerGeneration ||
		verified == nil || verified.ConfigRevision != attachment.ConnectorGeneration ||
		!same(verified.WorkspaceID, attachment.WorkspaceID) ||
		verified.RuntimeGeneration != attachment.RuntimeGeneration ||
		verified.BuildID != attachment.BuildID ||
		!settings.Computer.holds(attachment.WorkspaceID) {
		return nil
	}
	return attachment
}

// retain keeps the proof a write would destroy. Another app or tunnel is a real
// invalidation: the record carries no app identity.
func retain(before, after Settings) Settings {
	connector := after.Connector
	if connector.LastVerifiedAttachment != nil || connector.Attachment != nil {
		return after
	}
	prior := before.Connector
	if !same(prior.TunnelID, connector.TunnelID) || appName(prior) != appName(connector) {
		return after
	}
	attachment := capturable(before)
	if attachment == nil {
		return after
	}
	after.Connector.LastVerifiedAttachment = attachment
	return after
}

// appName is empty without a choice; a saved name never is.
func appName(connector Connector) string {
	if connector.ChatGPTApp == nil {
		return ""
	}
	return connector.ChatGPTApp.Name
}
