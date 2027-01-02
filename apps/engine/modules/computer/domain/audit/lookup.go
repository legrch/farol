package audit

import (
	"regexp"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// What a lookup answers. Only found proves anything.
const (
	Found       = "found"
	Unavailable = "unavailable"
	Incomplete  = "incomplete"
	NotRetained = "not_retained"
)

// LookupQuery names one retained read diagnostic.
type LookupQuery struct {
	Client                               identity.Client
	Writer                               string
	Counters                             []byte
	RequestID, WorkspaceID, RelativePath string
}

var requestPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// RequestID reports that a diagnostic may be asked for by id.
func RequestID(id string) bool {
	return requestPattern.MatchString(id)
}

// Binding reports that value is the digest an authorization grants. Anything
// else grants nothing.
func Binding(value string) bool {
	return digest.Valid(value)
}

// Workspace is the identity and the path a lookup searches for, when the
// owner's index names the workspace once and the path is stored as asked.
func Workspace(labels []Label, workspaceID, relativePath string) (workspace string, ok bool) {
	label, found := match(labels, func(l Label) bool { return l.WorkspaceID == workspaceID })
	if !found || clean(relativePath, pathLimit, true) != relativePath {
		return "", false
	}
	return Identity(label.WorkspaceID), true
}

// Diagnosed are the retained refusals of one read at one path.
func Diagnosed(entries []Entry, source Source, requestID, workspace, relativePath string) []Entry {
	var found []Entry
	for _, entry := range entries {
		if entry.Source == string(source) && entry.RequestID != nil && *entry.RequestID == requestID && entry.Kind == "computer_workspace_read" &&
			entry.Target.WorkspaceIdentity != nil && *entry.Target.WorkspaceIdentity == workspace &&
			entry.Target.RelativePath != nil && *entry.Target.RelativePath == relativePath && entry.ReadDiagnostic != nil {
			found = append(found, entry)
		}
	}
	return found
}
