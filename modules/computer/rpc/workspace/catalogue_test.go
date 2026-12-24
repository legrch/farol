package workspace

import (
	"fmt"
	"strings"
	"testing"

	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	"github.com/legrch/farol/transport/desktop"
)

// catalogues answers with what fill adds to the identity that was asked for.
func catalogues(fill func(*workspacesvc.CatalogueResult)) answers {
	return func(u *useCases) {
		u.catalogue = func(q workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error) {
			out := &workspacesvc.CatalogueResult{OwnerID: q.OwnerID, SessionID: q.SessionID, TaskID: q.TaskID, TaskEpoch: q.TaskEpoch, ParticipantID: q.ParticipantID,
				TurnID: q.TurnID, Generation: q.Generation, CallID: q.CallID, Consistency: "twice-checked", Next: "bootstrap"}
			fill(out)
			return out, nil
		}
	}
}

// brokenRoots are roots the wire does not know, by what is wrong.
func brokenRoots() map[string]workspacesvc.Root {
	return map[string]workspacesvc.Root{
		"root without a path":         {Device: "1", Inode: "2"},
		"root over its bound":         {Path: strings.Repeat("x", 4097), Device: "1", Inode: "2"},
		"root outside UTF-8":          {Path: "/\xff", Device: "1", Inode: "2"},
		"root without a device":       {Path: "/disposable", Inode: "2"},
		"device with a leading zero":  {Path: "/disposable", Device: "01", Inode: "2"},
		"device with a sign":          {Path: "/disposable", Device: "+1", Inode: "2"},
		"inode past its range":        {Path: "/disposable", Device: "1", Inode: "18446744073709551616"},
		"inode that is no number":     {Path: "/disposable", Device: "1", Inode: "0x2"},
		"inode with a space after it": {Path: "/disposable", Device: "1", Inode: "2 "},
	}
}

func catalogueExchanges() map[string]exchange {
	root := workspacesvc.Root{Path: "/disposable/<a>", Device: "18446744073709551615", Inode: "0"}
	entries := func(found ...workspacesvc.CatalogueEntry) answers {
		return catalogues(func(out *workspacesvc.CatalogueResult) { out.Workspaces = found })
	}
	usable := workspacesvc.CatalogueEntry{WorkspaceID: "workspace", Root: "/disposable/<a>", ApprovedRoot: root}
	refused := func(code, source, stage, reason string) workspacesvc.CatalogueEntry {
		return workspacesvc.CatalogueEntry{WorkspaceID: "refused", Root: "/disposable", ApprovedRoot: root, Refusal: workspacesvc.CatalogueRefusal{Code: code, Source: source, Stage: stage, Reason: reason}}
	}
	many := func(count int, path string) answers {
		found := make([]workspacesvc.CatalogueEntry, count)
		for i := range found {
			found[i] = workspacesvc.CatalogueEntry{WorkspaceID: fmt.Sprintf("work%d", i), Root: path, ApprovedRoot: workspacesvc.Root{Path: path, Device: "1", Inode: "2"}}
		}
		return entries(found...)
	}
	shared := usable
	shared.WorkspaceID, shared.WritableByOthers = "shared", true
	markedRefusal := refused("WORKSPACE_NOT_FOUND", "native-workspace", "", "")
	markedRefusal.WritableByOthers = true
	unnamed, rootless := usable, usable
	unnamed.WorkspaceID, rootless.Root = "", ""
	broken := refused("WORKSPACE_NOT_FOUND", "native-workspace", "", "")
	broken.Root, broken.ApprovedRoot = "\xff", workspacesvc.Root{Path: "\xff"}
	plain := entries(usable)
	given := map[string]answers{
		"usable, shared and refused":           entries(usable, shared, refused("WORKSPACE_PATH_REFUSED", "native-workspace", "root", "unsafe_root"), refused("WORKSPACE_NOT_FOUND", "native-workspace", "", "")),
		"no workspaces":                        entries(),
		"an empty list":                        entries([]workspacesvc.CatalogueEntry{}...),
		"the same workspace twice":             entries(usable, usable),
		"the most workspaces":                  many(32, "/disposable"),
		"a workspace too many":                 many(33, "/disposable"),
		"answer over the frame":                many(32, "/"+strings.Repeat("<", 4095)),
		"refused with a private reason":        entries(refused("WORKSPACE_PATH_REFUSED", "native-workspace", "root", "/private/path")),
		"refused with an unknown code":         entries(refused("PRIVATE_CODE", "native-workspace", "root", "unsafe_root")),
		"refused by an unknown source":         entries(refused("WORKSPACE_NOT_FOUND", "a private source", "", "")),
		"refused with a root outside the wire": entries(broken),
		"refused and shared":                   entries(markedRefusal),
		"workspace without a name":             entries(unnamed),
		"workspace without a root":             entries(rootless),
		"broken after a workspace":             entries(usable, rootless),
		"no consistency":                       catalogues(func(out *workspacesvc.CatalogueResult) { out.Consistency = "" }),
		"next step outside UTF-8":              catalogues(func(out *workspacesvc.CatalogueResult) { out.Next = "\xff" }),
		"next step over its bound":             catalogues(func(out *workspacesvc.CatalogueResult) { out.Next = strings.Repeat("x", 4097) }),
		"identity left behind":                 catalogues(func(out *workspacesvc.CatalogueResult) { *out = workspacesvc.CatalogueResult{} }),
	}
	for name, root := range brokenRoots() {
		entry := usable
		entry.ApprovedRoot = root
		given[name] = entries(entry)
	}
	for _, field := range identityFields {
		given["crossed "+field] = catalogues(func(out *workspacesvc.CatalogueResult) { crossed(out, field) })
	}
	cases := joined(exchanges(identityBody, plain), answered(identityBody, given), refusedBodies(plain, map[string]string{
		"a workspace": naming(`"workspaceId":"workspace"`),
	}), map[string]exchange{
		"request ID outside the wire":      {body: identityBody, answer: plain, request: "bad id"},
		"profile outside the wire":         {body: identityBody, answer: plain, profile: "bad profile"},
		"operation ID on another body":     {body: "{}", answer: plain, operation: "operation"},
		"cancelled with an operation ID":   {body: identityBody, answer: plain, operation: "operation", leaves: leavesBefore},
		"cancelled at a refused admission": {body: identityBody, answer: plain, admit: refuses("AUTHORITY_EXPIRED", "task-grant"), leaves: leavesAtAdmission, admissions: 1},
	})
	return leavingAtAdmission(cases)
}

// leavingAtAdmission says that a use case is not asked for a caller that left
// while the lease was taken.
func leavingAtAdmission(cases map[string]exchange) map[string]exchange {
	left := cases["cancelled at admission"]
	left.calls = 0
	cases["cancelled at admission"] = left
	return cases
}

func TestCatalogueGivesTheRecordedAnswers(t *testing.T) {
	serve := over(desktop.CatalogueMethod)
	matchRecords(t, "catalogue.json", catalogueExchanges(), func(t *testing.T, e exchange) recorded { return e.run(t, serve) })
}
