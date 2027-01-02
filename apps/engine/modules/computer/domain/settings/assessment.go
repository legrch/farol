package settings

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Assessment describes one shown document. None of it is saved.
type Assessment struct {
	BuildID            string
	RuntimeCurrent     bool
	Confirmed          bool
	SelectedApp        string
	ConnectorUncertain bool
	Recovery           *connector.KeyRecovery
	Folders            []FolderAssessment
	TaskReady          bool
	Holds              SavedHolds
}

// FolderAssessment names one saved folder in document order.
type FolderAssessment struct {
	WorkspaceID   string
	Checked       bool
	ReadCandidate bool
}

// SavedHolds shows each exception separately. Chat is added only where
// the command depends on ChatGPT.
type SavedHolds struct {
	Ordinary   bool
	Recovering bool
	Checking   bool
	Chat       bool
}

// Describe judges each proof independently, even when Finish is held.
func Describe(d *document.Object, buildID string, retained *connector.KeyRecovery) Assessment {
	held, err := record(d)
	out := Assessment{BuildID: buildID}
	if err != nil {
		out.ConnectorUncertain = true
	} else {
		out.RuntimeCurrent = held.Running(buildID)
		out.Confirmed = held.Connector.Confirmed()
		out.SelectedApp, _ = held.Connector.SelectedApp()
		out.ConnectorUncertain = held.Uncertain()
		out.Recovery = publicRecovery(held, retained)
	}
	chat := d.At("setup.chatgpt")
	knownAccount := chat.At("verified") != nil && !chat.Flag("outcomeUnknown")
	out.TaskReady = knownAccount && chat.Flag("configured") && chat.Text("reachable") == "reachable"
	folders := d.List("computer.workspaces")
	pending, _ := folderAt(folders, d.Text("computer.pendingEdit.workspaceId"))
	base := pending != nil || d.Flag("setup.hosts.outcomeUnknown") || d.Flag("setup.verify.outcomeUnknown")
	fileUnknown := d.Flag("setup.computer.outcomeUnknown")
	out.Holds = SavedHolds{
		Ordinary:   base || fileUnknown || out.ConnectorUncertain,
		Recovering: base || fileUnknown || (out.ConnectorUncertain && out.Recovery == nil),
		Checking:   base || out.ConnectorUncertain,
		Chat:       chat.Flag("outcomeUnknown"),
	}
	evidence := folderEvidence{
		saved:        d,
		buildID:      buildID,
		verified:     d.At("setup.computer.verified"),
		knownAccount: knownAccount,
	}
	out.Folders = make([]FolderAssessment, 0, len(folders))
	for _, member := range folders {
		folder, _ := member.(*document.Object)
		out.Folders = append(out.Folders, evidence.Assessment(folder))
	}
	return out
}

// Unread is the assessment of a document that a submitted write may have replaced:
// it offers no task until the file is read again.
func (a Assessment) Unread() Assessment {
	a.TaskReady = false
	a.Folders = slices.Clone(a.Folders)
	for i := range a.Folders {
		a.Folders[i].ReadCandidate = false
	}
	return a
}

// Recovery reports the public identity, including a bare fence after a restart.
func Recovery(d *document.Object, retained *connector.KeyRecovery) *connector.KeyRecovery {
	if d == nil {
		return nil
	}
	held, err := record(d)
	if err != nil {
		return nil
	}
	return publicRecovery(held, retained)
}

func publicRecovery(held connector.Settings, retained *connector.KeyRecovery) *connector.KeyRecovery {
	if !held.CredentialFenced() {
		return nil
	}
	out := &connector.KeyRecovery{
		Generation: held.Connector.Generation,
		Revision:   held.Revision,
	}
	if retained != nil && retained.Generation == out.Generation && retained.Revision == out.Revision && retained.TunnelID != nil {
		tunnel := *retained.TunnelID
		out.TunnelID = &tunnel
	}
	return out
}

func currentVerification(d *document.Object, buildID string) bool {
	verified := d.At("setup.computer.verified")
	selected, _ := folderAt(d.List("computer.workspaces"), verified.Text("workspaceId"))
	return selected != nil && !d.Flag("setup.computer.outcomeUnknown") && verified.Text("buildId") == buildID &&
		verified.Count("configRevision") == d.Count("computer.generation")
}

// folderChecked reports this build's check of the folder's own identity at the
// current generation. A folder saved before folders had checks of their own has
// no member for one: it stands on the verification, where that named it.
func folderChecked(d, folder *document.Object, buildID string) bool {
	named, check := folder.At("rootIdentity"), folder.At("accessCheck")
	if named == nil || buildID == "" || d.Flag("setup.computer.outcomeUnknown") {
		return false
	}
	if _, stated := folder.Member("accessCheck"); !stated {
		return currentVerification(d, buildID) && folder.Text("workspaceId") == d.Text("setup.computer.verified.workspaceId") && d.Text("setup.computer.reachable") == "reachable"
	}
	return check != nil && check.Text("buildId") == buildID &&
		check.Count("computerGeneration") == d.Count("computer.generation") &&
		check.Text("rootIdentity.device") == named.Text("device") &&
		check.Text("rootIdentity.inode") == named.Text("inode")
}

type folderEvidence struct {
	saved        *document.Object
	verified     *document.Object
	buildID      string
	knownAccount bool
}

// Assessment keeps a folder's own proof separate from the single folder that
// the account and verification name for a read-only task.
func (e folderEvidence) Assessment(folder *document.Object) FolderAssessment {
	id := folder.Text("workspaceId")
	checked := folderChecked(e.saved, folder, e.buildID)
	return FolderAssessment{
		WorkspaceID: id,
		Checked:     checked,
		ReadCandidate: checked && folder.Text("access") == "read" && e.knownAccount &&
			id == e.verified.Text("workspaceId") && e.verified.Count("configRevision") == e.saved.Count("computer.generation"),
	}
}
