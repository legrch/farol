// Package plan derives the identities of self-test operations and their children.
package plan

import "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"

// IDs are a plan's operation identifiers, all allocated by the caller before
// the first effect. They grant no execution authority.
type IDs struct {
	Run, Write, WriteCall, Edit, EditCall, Quick, QuickCall, QuickCancel, Cancel, CancelCall, CancelOperation string
	Catalogue, Bootstrap, List, Read, Search, DirectorySearch                                                 string
	GitVersion, GitVersionCall, GitVersionCancel                                                              string
}

// DeriveIDs is the bounded derivation of plan version 1 to 4 that ties each
// child to the original durable scratch identity run. It is correlation
// only, never an admission decision. It reports the IDs valid under valid,
// the operation ID syntax; any other version is invalid.
func DeriveIDs(run string, version uint8, valid func(string) bool) (IDs, bool) {
	var ids IDs
	switch version {
	case 1:
		ids = IDs{Run: run, Write: run + "-st1-write", WriteCall: run + "-st1-write-call", Edit: run + "-st1-edit", EditCall: run + "-st1-edit-call", Quick: run + "-st1-quick", QuickCall: run + "-st1-quick-call", QuickCancel: run + "-st1-quick-unused-cancel", Cancel: run + "-st1-cancel", CancelCall: run + "-st1-cancel-call", CancelOperation: run + "-st1-cancel-op"}
	case 2:
		ids = IDs{Run: run, Write: run + "-st2-write", WriteCall: run + "-st2-write-call", Edit: run + "-st2-edit", EditCall: run + "-st2-edit-call", Quick: run + "-st2-quick", QuickCall: run + "-st2-quick-call", QuickCancel: run + "-st2-quick-unused-cancel", Cancel: run + "-st2-cancel", CancelCall: run + "-st2-cancel-call", CancelOperation: run + "-st2-cancel-op", Catalogue: run + "-st2-catalogue", Bootstrap: run + "-st2-bootstrap", List: run + "-st2-list", Read: run + "-st2-read", Search: run + "-st2-search"}
	case 3:
		ids = IDs{Run: run, Write: run + "-st3-write", WriteCall: run + "-st3-write-call", Edit: run + "-st3-edit", EditCall: run + "-st3-edit-call", Quick: run + "-st3-quick", QuickCall: run + "-st3-quick-call", QuickCancel: run + "-st3-quick-unused-cancel", Cancel: run + "-st3-cancel", CancelCall: run + "-st3-cancel-call", CancelOperation: run + "-st3-cancel-op", Catalogue: run + "-st3-catalogue", Bootstrap: run + "-st3-bootstrap", List: run + "-st3-list", Read: run + "-st3-read", Search: run + "-st3-search", DirectorySearch: run + "-st3-directory-search"}
	case 4:
		ids = IDs{Run: run, Write: run + "-st4-write", WriteCall: run + "-st4-write-call", Edit: run + "-st4-edit", EditCall: run + "-st4-edit-call", Quick: run + "-st4-quick", QuickCall: run + "-st4-quick-call", QuickCancel: run + "-st4-quick-unused-cancel", Cancel: run + "-st4-cancel", CancelCall: run + "-st4-cancel-call", CancelOperation: run + "-st4-cancel-op", Catalogue: run + "-st4-catalogue", Bootstrap: run + "-st4-bootstrap", List: run + "-st4-list", Read: run + "-st4-read", Search: run + "-st4-search", DirectorySearch: run + "-st4-directory-search", GitVersion: run + "-st4-git-version", GitVersionCall: run + "-st4-git-version-call", GitVersionCancel: run + "-st4-git-version-unused-cancel"}
	default:
		return IDs{Run: run}, false
	}
	return ids, ids.Valid(valid)
}

// Valid reports run a scratch leaf and every present identifier valid under
// valid and distinct. The read identifiers are all present or all absent,
// and so are the Git identifiers.
func (ids IDs) Valid(valid func(string) bool) bool {
	if valid == nil || !mutation.ScratchLeaf(mutation.ScratchPath(ids.Run)) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range []string{ids.Run, ids.Write, ids.WriteCall, ids.Edit, ids.EditCall, ids.Quick, ids.QuickCall, ids.QuickCancel, ids.Cancel, ids.CancelCall, ids.CancelOperation} {
		if !valid(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	reads := []string{ids.Catalogue, ids.Bootstrap, ids.List, ids.Read, ids.Search}
	if reads[0] != "" || reads[1] != "" || reads[2] != "" || reads[3] != "" || reads[4] != "" {
		for _, id := range reads {
			if !valid(id) || seen[id] {
				return false
			}
			seen[id] = true
		}
	}
	if ids.DirectorySearch != "" && (!valid(ids.DirectorySearch) || seen[ids.DirectorySearch]) {
		return false
	}
	if ids.DirectorySearch != "" {
		seen[ids.DirectorySearch] = true
	}
	if ids.GitVersion != "" || ids.GitVersionCall != "" || ids.GitVersionCancel != "" {
		for _, id := range []string{ids.GitVersion, ids.GitVersionCall, ids.GitVersionCancel} {
			if !valid(id) || seen[id] {
				return false
			}
			seen[id] = true
		}
	}
	return true
}

// Collectors names the fixed children of an original parent that runtime
// Close joins: for each plan version 1 to 4 whose identifiers derive valid
// under valid, the quick and cancel shell checks and, for version 4, the Git
// availability check. Each is a process the plan may have started; a name
// with no live collection joins nothing. It names none for an invalid parent.
func Collectors(original string, valid func(string) bool) []string {
	var children []string
	for version := uint8(1); version <= 4; version++ {
		ids, ok := DeriveIDs(original, version, valid)
		if !ok {
			continue
		}
		children = append(children, ids.Quick, ids.Cancel)
		if ids.GitVersion != "" {
			children = append(children, ids.GitVersion)
		}
	}
	return children
}
