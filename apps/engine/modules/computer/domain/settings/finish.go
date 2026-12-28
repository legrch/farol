package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// Reading is one read of the ChatGPT page: which document, and when among its
// reads.
type Reading struct{ DocumentGeneration, Sequence int64 }

// SignInCheck is the sign-in check the owner made in setup.
type SignInCheck struct {
	BuildID string
	Binding Reading
}

// SignIn is what the desktop alone sees of the sign-in: the page as it is now,
// and the check it is held against. The zero value saw nothing.
type SignIn struct {
	State   string
	Binding *Reading
	Check   *SignInCheck
}

// SignInOf reads what the desktop states of it; nil saw nothing.
func SignInOf(stated *document.Object) (SignIn, error) {
	if stated == nil {
		return SignIn{}, nil
	}
	return as[SignIn](stated)
}

// stands reports a page that is signed in and still the document of the check.
func (s SignIn) stands(buildID string) bool {
	return s.State == "authenticated" && s.Binding != nil && s.Check != nil && s.Check.BuildID == buildID &&
		s.Check.Binding.DocumentGeneration == s.Binding.DocumentGeneration &&
		s.Binding.Sequence >= s.Check.Binding.Sequence
}

// Complete reports that every setup step holds now, under the running build: the
// sign-in, each folder, the connection and the app that answered over it. Only a
// first Finish asks it (Completing). The window shows the same steps from
// apps/desktop/renderer/checkpoint/completion.ts, which decides nothing.
func Complete(d *document.Object, seen SignIn, buildID string) bool {
	held, err := record(d)
	return err == nil && buildID != "" && d.Get("computer.pendingEdit") == nil && !held.Uncertain() &&
		seen.stands(buildID) && !d.Flag("setup.chatgpt.outcomeUnknown") &&
		d.Text("setup.chatgpt.verified.buildId") == buildID && d.Text("setup.chatgpt.reachable") == "reachable" &&
		foldersChecked(d, buildID) && held.Running(buildID) && held.Answered(buildID)
}

// foldersChecked reports a current verification of a saved folder, and a current
// check of every one.
func foldersChecked(d *document.Object, buildID string) bool {
	verified := d.At("setup.computer.verified")
	folders := d.List("computer.workspaces")
	selected, _ := folderAt(folders, verified.Text("workspaceId"))
	if selected == nil || d.Flag("setup.computer.outcomeUnknown") || verified.Text("buildId") != buildID ||
		verified.Count("configRevision") != d.Count("computer.generation") {
		return false
	}
	for _, member := range folders {
		folder, _ := member.(*document.Object)
		if !folderChecked(d, folder, folder == selected, buildID) {
			return false
		}
	}
	return true
}

// folderChecked reports this build's check of the folder's own identity at the
// current generation. A folder saved before folders had checks of their own has
// no member for one: it stands on the verification, where that named it.
func folderChecked(d, folder *document.Object, selected bool, buildID string) bool {
	identity, check := folder.At("rootIdentity"), folder.At("accessCheck")
	if identity == nil {
		return false
	}
	if _, stated := folder.Member("accessCheck"); !stated {
		return selected && d.Text("setup.computer.reachable") == "reachable"
	}
	return check != nil && check.Text("buildId") == buildID &&
		check.Count("computerGeneration") == d.Count("computer.generation") &&
		check.Text("rootIdentity.device") == identity.Text("device") &&
		check.Text("rootIdentity.inode") == identity.Text("inode")
}
