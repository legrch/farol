package connector

import "slices"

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
