package audit

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/verdict"
)

// Stored reads one line of a segment. The workspace shown is the label its
// identity has now; a line whose identity no label proves keeps neither a name
// nor a path.
func Stored(line []byte, labels []Label) (Entry, bool) {
	in, ok := fields.Members(line)
	if !ok {
		return Entry{}, false
	}
	target, ok := fields.Members(in["target"])
	if !ok {
		return Entry{}, false
	}
	identity, _ := fields.Text(target["workspaceIdentity"])
	label, found := match(labels, func(l Label) bool { return identity != "" && identity == Identity(l.WorkspaceID) })
	_, supplied := target["workspace"]
	relative, path := target["relativePath"]
	delete(target, "workspace")
	delete(target, "workspaceIdentity")
	delete(target, "relativePath")
	if supplied {
		name := unknownWorkspace
		if found {
			name = label.Label
		}
		target["workspace"] = fields.Marshal(name)
	}
	if found {
		target["workspaceIdentity"] = fields.Marshal(identity)
		if path {
			target["relativePath"] = relative
		}
	}
	in["target"] = fields.Encoded(target)
	return parse(verdict.Readable(in))
}

// resolved reads the members of one row that names no workspace, before the
// start binding: workspace is the identifier the caller used, matched exactly
// against the owner's index, and nil where the operation had none.
func resolved(in fields.Object, workspace *string, labels []Label) (Entry, bool) {
	target, ok := fields.Members(in["target"])
	if !ok || target["workspace"] != nil || target["workspaceIdentity"] != nil {
		return Entry{}, false
	}
	relative, path := target["relativePath"]
	delete(target, "relativePath")
	if workspace != nil {
		label, found := match(labels, func(l Label) bool { return l.WorkspaceID == *workspace })
		name := unknownWorkspace
		if found {
			name = label.Label
			target["workspaceIdentity"] = fields.Marshal(Identity(label.WorkspaceID))
			if path {
				target["relativePath"] = relative
			}
		}
		target["workspace"] = fields.Marshal(name)
	}
	in["target"] = fields.Encoded(target)
	return parse(in)
}

// accept binds a confirmed start of a command to its operation: until then the
// reference is only the one its caller asked for.
func accept(entry Entry) {
	if entry.Execution != nil && entry.Kind == "computer_shell_start" && entry.Outcome == "done" && entry.OperationRef != nil {
		entry.OperationRef.Binding = "accepted"
	}
}

// Time is when the entry of one stored line was recorded, whatever workspace it
// names now. Retention reads nothing else of a line.
func Time(line []byte) (int64, bool) {
	in, ok := fields.Members(line)
	if !ok {
		return 0, false
	}
	entry, ok := parse(verdict.Readable(in))
	return entry.At, ok
}

// StoredLabel is one label of the owner index file; a value that is not text is
// shown as unrepresentable.
func StoredLabel(id string, value []byte) (Label, bool) {
	label, ok := NewLabel(id, "")
	label.Label = ownerText(value, labelLimit, false)
	return label, ok
}
