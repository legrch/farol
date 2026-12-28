package custody

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Checks is the owner of the app verification as a connection check asks it.
type Checks struct{ Custody *Service }

var _ capability.CheckAttachments = Checks{}

// beyondWrite are the codes of an unknown record that already tell the desktop
// more than that a write failed, as it has always read them.
var beyondWrite = map[string]bool{
	codeRuntime:                               true,
	"SETTINGS_SAVED_ACCESS_UNPROVEN":          true,
	"SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART": true,
}

// Attach records the proof of a check over scope. The test has run, so no
// answer refuses it: a write that failed, or is not known as saved, is unsaved,
// and everything else that was not recorded is a change.
func (c Checks) Attach(ctx context.Context, scope connector.AppScope, admit func() bool) connector.AttachmentRecord {
	result, err := c.Custody.Attach(ctx, AttachCommand{Wanted: &connector.Wanted{WorkspaceID: scope.WorkspaceID}, Scope: &scope, Admit: admit})
	switch {
	case err != nil:
		return connector.AttachmentUnsaved
	case result.Status == Done:
		return connector.AttachmentRecorded
	case result.Status == Refused && (result.Code == codeWrite || result.Code == "SETTINGS_NOT_SAVED"):
		return connector.AttachmentUnsaved
	case result.Status == Refused || beyondWrite[result.Code]:
		return connector.AttachmentChanged
	}
	return connector.AttachmentUnsaved
}
