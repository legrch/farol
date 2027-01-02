package settings

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Restorable is one document as a resume of the connector reads it.
func Restorable(d *document.Object) (connector.Restorable, error) {
	held, err := record(d)
	return connector.Restorable{
		Settings:          held,
		TaskRoute:         relying(d),
		PendingEdit:       d.Get("computer.pendingEdit") != nil,
		ComputerReachable: snapshot.Reachability(d.Text("setup.computer.reachable")),
		ComputerUnknown:   d.Flag("setup.computer.outcomeUnknown"),
	}, err
}

// OwnRefresh reports that between the two documents exactly one write landed,
// and that it is the resume's own check of that folder under that build.
func OwnRefresh(before, after *document.Object, workspaceID, buildID string) bool {
	was, err := Restorable(before)
	if err != nil {
		return false
	}
	now, err := Restorable(after)
	if err != nil {
		return false
	}
	return connector.Refresh{
		Before:       was,
		BeforeRecord: document.Compact(before.At("computer")),
		After:        now,
		AfterRecord:  document.Compact(after.At("computer")),
		WorkspaceID:  workspaceID,
		BuildID:      buildID,
	}.Own()
}

// Folders is the Computer section of a document with its folders.
func Folders(d *document.Object) (snapshot.Computer, error) {
	computer, _, err := saved(d)
	return computer, err
}

// Reverified chooses the folder that is checked over an unknown file mark: only
// one already bound to an identity, since an unattended check binds none. The
// folder of the write comes first, then one that held a check, then one open for
// writing, and among equals the first saved.
func Reverified(folders []snapshot.Workspace, written string) (snapshot.Workspace, bool) {
	rank := func(folder snapshot.Workspace) int {
		out := 0
		if folder.WorkspaceID == written {
			out += 4
		}
		if folder.AccessCheck != nil {
			out += 2
		}
		if folder.Access == "write" {
			out++
		}
		return out
	}
	bound := slices.DeleteFunc(slices.Clone(folders), func(folder snapshot.Workspace) bool {
		return folder.RootIdentity == nil
	})
	if len(bound) == 0 {
		return snapshot.Workspace{}, false
	}
	// MaxFunc keeps the first of the equal ones.
	return slices.MaxFunc(bound, func(a, b snapshot.Workspace) int { return rank(a) - rank(b) }), true
}
