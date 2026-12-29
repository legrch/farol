package connector

import (
	"regexp"
	"slices"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	kerneluuid "github.com/legrch/farol/apps/engine/kernel/domain/uuid"
)

// SelectApp saves the owner's ChatGPT app choice. Another name withdraws both
// attachments: the proof carries no app identity.
func SelectApp(settings Settings, selection AppSelection) (Delta, error) {
	connector := settings.Connector
	if settings.Connect.OutcomeUnknown || connector.runtimeUnknown() {
		return Delta{}, RefusedAppUnknown
	}
	if connector.TunnelID == nil || *connector.TunnelID != selection.TunnelID ||
		connector.Generation != selection.ConnectorGeneration {
		return Delta{}, RefusedAppChanged
	}
	next := settings
	next.Revision++
	next.Connector.ChatGPTApp = &selection
	if connector.ChatGPTApp == nil || connector.ChatGPTApp.Name != selection.Name {
		next.Connector.Attachment, next.Connector.LastVerifiedAttachment = nil, nil
		next.Connect = pendingReadiness(settings.Connect, connector, "Check the selected app in ChatGPT.")
	}
	return Apply(settings, next, false)
}

// RestartedApp is the choice a ready restart carries into its new generation,
// nil when there is nothing to save. The choice only routes a check; the proof
// is never carried.
func RestartedApp(settings Settings) *AppSelection {
	connector := settings.Connector
	selected, runtime := connector.ChatGPTApp, connector.Runtime
	if selected == nil || connector.TunnelID == nil || selected.TunnelID != *connector.TunnelID ||
		// The generation it already has needs no write; a later one is not ours.
		selected.ConnectorGeneration >= connector.Generation ||
		connector.AppPending() || settings.Connect.OutcomeUnknown ||
		runtime == nil || runtime.State != RuntimeReady ||
		runtime.ConnectorGeneration != connector.Generation ||
		runtime.ComputerGeneration != settings.Computer.Generation {
		return nil
	}
	carried := *selected
	carried.ConnectorGeneration = connector.Generation
	return &carried
}

// Selection is the workspace a connection is for: the folder of the current
// Computer verification, or nil where no folder is configured. Configured
// folders without a current verification select nothing, not even nil.
func (c Computer) Selection() (*string, bool) {
	if len(c.Workspaces) == 0 {
		return nil, true
	}
	verified := c.Verification
	if verified == nil || verified.WorkspaceID == nil || !c.selects(verified.WorkspaceID) {
		return nil, false
	}
	return verified.WorkspaceID, true
}

// Selected reports that the connection is for exactly this workspace now.
func (c Computer) Selected(workspaceID *string) bool {
	selection, ok := c.Selection()
	return ok && same(selection, workspaceID)
}

// SelectedApp is the ChatGPT app the owner chose for the current tunnel and
// connector generation. It routes a check and proves nothing.
func (c Connector) SelectedApp() (string, bool) {
	selected := c.ChatGPTApp
	if selected == nil || c.TunnelID == nil || selected.TunnelID != *c.TunnelID || selected.ConnectorGeneration != c.Generation {
		return "", false
	}
	return selected.Name, true
}

// Wanted is the workspace a caller asks about: a folder, or nil for none.
type Wanted struct{ WorkspaceID *string }

// CurrentAttachment is the saved proof that still stands for the live runtime
// and Computer authority, or nil. The check that made it consumed its
// challenge, so a later read-only check uses the proof. A wanted workspace,
// when given, must be the one it proved.
func CurrentAttachment(settings Settings, buildID string, wanted *Wanted) *Attachment {
	connector := settings.Connector
	runtime, attachment, verified := connector.Runtime, connector.Attachment, settings.Connect.Verified
	selection, selected := settings.Computer.Selection()
	if attachment == nil || connector.Challenge != nil || runtime == nil || runtime.State != RuntimeReady ||
		connector.TunnelID == nil || *connector.TunnelID != attachment.TunnelID ||
		connector.Generation != attachment.ConnectorGeneration ||
		runtime.RuntimeGeneration != attachment.RuntimeGeneration ||
		runtime.ComputerGeneration != attachment.ComputerGeneration ||
		runtime.BuildID != attachment.BuildID || runtime.BuildID != buildID ||
		settings.Computer.Generation != attachment.ComputerGeneration ||
		!selected || !same(selection, attachment.WorkspaceID) ||
		verified == nil || !same(verified.WorkspaceID, attachment.WorkspaceID) ||
		verified.RuntimeGeneration != attachment.RuntimeGeneration ||
		settings.Connect.OutcomeUnknown ||
		wanted != nil && !same(wanted.WorkspaceID, attachment.WorkspaceID) {
		return nil
	}
	return attachment
}

// AppScope binds one app verification to exactly what it was asked for. An
// empty AppName asks nothing about the app.
type AppScope struct {
	TunnelID            string
	ConnectorGeneration uint64
	ComputerGeneration  uint64
	RuntimeGeneration   string
	ChallengeSHA256     string
	BuildID             string
	WorkspaceID         *string
	AppName             string
}

// Beginning is the scope that a check asked now is over, or none where no Send
// could be claimed for it.
func Beginning(settings Settings, buildID string) (AppScope, bool) {
	connector := settings.Connector
	runtime, challenge := connector.Runtime, connector.Challenge
	app, chosen := connector.SelectedApp()
	selection, selected := settings.Computer.Selection()
	if !chosen || !selected || connector.TunnelID == nil || runtime == nil || challenge == nil {
		return AppScope{}, false
	}
	scope := AppScope{TunnelID: *connector.TunnelID, ConnectorGeneration: connector.Generation,
		ComputerGeneration: settings.Computer.Generation, RuntimeGeneration: runtime.RuntimeGeneration,
		ChallengeSHA256: challenge.ChallengeSHA256, BuildID: buildID, WorkspaceID: selection, AppName: app}
	return scope, scope.Claimable(settings)
}

// Same reports that both scopes name the same check.
func (s AppScope) Same(other AppScope) bool {
	a, b := s, other
	a.WorkspaceID, b.WorkspaceID = nil, nil
	return a == b && same(s.WorkspaceID, other.WorkspaceID)
}

// Claimable reports that a Send may be claimed for this scope: a ready runtime
// of these generations and this build waits for the answer to exactly this
// challenge. An answered challenge is consumed, whether or not a claim file
// records it.
func (s AppScope) Claimable(settings Settings) bool {
	connector := settings.Connector
	runtime, challenge := connector.Runtime, connector.Challenge
	return s.Current(settings) &&
		runtime.State == RuntimeReady && runtime.ConnectorGeneration == s.ConnectorGeneration &&
		runtime.ComputerGeneration == s.ComputerGeneration &&
		challenge != nil && challenge.ChallengeSHA256 == s.ChallengeSHA256 &&
		challenge.RuntimeGeneration == s.RuntimeGeneration && challenge.BuildID == s.BuildID &&
		challenge.ComputerGeneration == s.ComputerGeneration
}

// Current reports that the settings still are what a check was asked over, for
// reading its proof: a consumed challenge is read from the proof that consumed
// it. It grants no Send.
func (s AppScope) Current(settings Settings) bool {
	selection, selected := settings.Computer.Selection()
	return selected && same(selection, s.WorkspaceID) && s.bound(settings)
}

// bound is everything of Current but the selection of the folder.
func (s AppScope) bound(settings Settings) bool {
	connector := settings.Connector
	runtime := connector.Runtime
	if settings.Computer.Generation != s.ComputerGeneration ||
		connector.TunnelID == nil || *connector.TunnelID != s.TunnelID ||
		connector.Generation != s.ConnectorGeneration ||
		runtime == nil || runtime.RuntimeGeneration != s.RuntimeGeneration || runtime.BuildID != s.BuildID {
		return false
	}
	var challenge string
	if connector.Challenge != nil {
		challenge = connector.Challenge.ChallengeSHA256
	} else if attached := CurrentAttachment(settings, s.BuildID, &Wanted{WorkspaceID: s.WorkspaceID}); attached != nil {
		challenge = attached.ChallengeSHA256
	}
	if challenge == "" || challenge != s.ChallengeSHA256 {
		return false
	}
	if s.AppName == "" {
		return true
	}
	app, chosen := connector.SelectedApp()
	return chosen && app == s.AppName
}

// SeparateScope is the second check the owner asked for beside an earlier one of
// unknown outcome. The field order is the one the claim stores.
type SeparateScope struct {
	TunnelID            string
	AppName             string
	ConnectorGeneration uint64
	ComputerGeneration  uint64
	RuntimeGeneration   string
	ChallengeSHA256     string
	BuildID             string
	WorkspaceID         *string
}

var (
	appLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)
)

// ValidDigest reports a SHA-256 in lowercase hexadecimal.
func ValidDigest(value string) bool { return digest.Valid(value) }

// Valid reports a scope of the desktop's closed shape.
func (s SeparateScope) Valid() bool {
	return ValidTunnelID(s.TunnelID) && appLabel.MatchString(s.AppName) &&
		s.ConnectorGeneration > 0 && s.ComputerGeneration > 0 &&
		ValidDigest(s.RuntimeGeneration) && ValidDigest(s.ChallengeSHA256) && ValidDigest(s.BuildID) &&
		(s.WorkspaceID == nil || kerneluuid.V4(*s.WorkspaceID))
}

// Current reports that the separate check may be asked over these settings: an
// app check is pending and nothing else is unknown in the connector record. It
// selects an explicit new check and settles nothing.
func (s SeparateScope) Current(settings Settings, buildID string) bool {
	connector := settings.Connector
	runtime, challenge := connector.Runtime, connector.Challenge
	app, chosen := connector.SelectedApp()
	selection, selected := settings.Computer.Selection()
	return s.Valid() && connector.AppPending() && settings.Connect.OutcomeUnknown && !settings.Uncertain() &&
		connector.Credential == CredentialStored && connector.TunnelClient != nil &&
		connector.TunnelID != nil && *connector.TunnelID == s.TunnelID &&
		chosen && app == s.AppName &&
		connector.Generation == s.ConnectorGeneration &&
		settings.Computer.Generation == s.ComputerGeneration &&
		runtime != nil && runtime.State == RuntimeReady &&
		runtime.ConnectorGeneration == connector.Generation &&
		runtime.ComputerGeneration == settings.Computer.Generation &&
		runtime.RuntimeGeneration == s.RuntimeGeneration &&
		runtime.BuildID == buildID && s.BuildID == buildID &&
		challenge != nil && challenge.ChallengeSHA256 == s.ChallengeSHA256 &&
		challenge.RuntimeGeneration == s.RuntimeGeneration && challenge.BuildID == buildID &&
		challenge.ComputerGeneration == s.ComputerGeneration &&
		selected && same(selection, s.WorkspaceID)
}

// CheckedOver is what one connection check was over, as its preparation found
// it. A record of the proof asks the settings against it, not against what they
// say by then.
type CheckedOver struct {
	Scope AppScope
	// Selected says a folder was selected, or that none is configured.
	Selected bool
	// Verified is the workspace verified last and Workspaces the configured ones
	// in document order. Both are kept only where nothing was selected: a check
	// then chose among them.
	Verified   *string
	Workspaces []string
}

// Over freezes what the settings say of a check asked over scope.
func Over(settings Settings, scope AppScope) CheckedOver {
	_, selected := settings.Computer.Selection()
	over := CheckedOver{Scope: scope, Selected: selected}
	if selected {
		return over
	}
	if verified := settings.Computer.Verification; verified != nil && verified.WorkspaceID != nil {
		last := *verified.WorkspaceID
		over.Verified = &last
	}
	for _, workspace := range settings.Computer.Workspaces {
		over.Workspaces = append(over.Workspaces, workspace.WorkspaceID)
	}
	return over
}

// Standing is what the settings still are of what a check was over.
type Standing uint8

const (
	// StandingChanged: the check is no longer the one of these settings.
	StandingChanged Standing = iota
	// StandingSelected: its proof may be recorded.
	StandingSelected
	// StandingUnverified: it still holds, over folders none of which is
	// verified, so nothing is recorded.
	StandingUnverified
)

// Judge compares the settings with what the check was over. A verification that
// selects a folder since is a change: the check was not asked over it.
func (c CheckedOver) Judge(settings Settings) Standing {
	if c.Selected {
		if c.Scope.Current(settings) {
			return StandingSelected
		}
		return StandingChanged
	}
	now := Over(settings, c.Scope)
	if now.Selected || !same(c.Verified, now.Verified) || !slices.Equal(c.Workspaces, now.Workspaces) ||
		!c.Scope.bound(settings) {
		return StandingChanged
	}
	return StandingUnverified
}

// AttachmentRecord is what became of the record of a verified check's proof.
type AttachmentRecord string

const (
	AttachmentRecorded AttachmentRecord = "recorded"
	// AttachmentUnverified: nothing is recorded over a folder that is not
	// verified.
	AttachmentUnverified AttachmentRecord = "unverified"
	// AttachmentChanged: what the check was over is no longer there to record
	// over, or the record was not taken for another reason than its write.
	AttachmentChanged AttachmentRecord = "changed"
	// AttachmentUnsaved: the write failed, or is not known to be saved.
	AttachmentUnsaved AttachmentRecord = "unsaved"
)
