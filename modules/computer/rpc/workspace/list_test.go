package workspace

import (
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

var listBody = naming(`"workspaceId":"workspace","relativePath":"a <b>/🌊"`)

// lists answers with what fill adds to the identity that was asked for.
func lists(fill func(*workspacesvc.ListResult)) answers {
	return func(u *useCases) {
		u.list = func(q workspacesvc.ListQuery) (*workspacesvc.ListResult, error) {
			out := &workspacesvc.ListResult{OwnerID: q.OwnerID, SessionID: q.SessionID, TaskID: q.TaskID, TaskEpoch: q.TaskEpoch, ParticipantID: q.ParticipantID,
				TurnID: q.TurnID, Generation: q.Generation, CallID: q.CallID, WorkspaceID: q.WorkspaceID, RelativePath: q.RelativePath}
			fill(out)
			return out, nil
		}
	}
}

func listExchanges() map[string]exchange {
	entries := func(names ...string) answers {
		return lists(func(out *workspacesvc.ListResult) { out.Entries = names })
	}
	unshown := func(counts store.Unshown) answers {
		return lists(func(out *workspacesvc.ListResult) { out.Entries, out.Unshown = []string{"one"}, counts })
	}
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("%03d%s", i, strings.Repeat("<", 252))
	}
	plain := entries("one", "two/")
	given := map[string]answers{
		"names and folders": entries("AGENTS.md", "one space.md", "日本語.md", "folder/", "<a> & \"b\"", "\u2028", "...", strings.Repeat("n", 255)+"/"),
		"cut short": lists(func(out *workspacesvc.ListResult) {
			out.Entries, out.Truncated = []string{"one"}, true
		}),
		"no entries":      entries(),
		"an empty list":   entries([]string{}...),
		"the most names":  entries(many[:500]...),
		"a name too many": entries(many...),
		"nothing but counts": lists(func(out *workspacesvc.ListResult) {
			out.Unshown = store.Unshown{Links: 1, HardLinks: 2, Special: 3, Unnamed: 4, TooLarge: 5, NotText: 6, StoppedEarly: true}
		}),
		"one count":     unshown(store.Unshown{Unnamed: 4294967295}),
		"stopped early": unshown(store.Unshown{StoppedEarly: true}),

		"path for a name":      entries("nested/file"),
		"path outside":         entries("../private"),
		"this folder":          entries("."),
		"the folder above":     entries("../"),
		"no name":              entries(""),
		"only a slash":         entries("/"),
		"two slashes":          entries("folder//"),
		"backslash":            entries(`a\b`),
		"file and folder":      entries("a", "a/"),
		"control character":    entries("bad\nname"),
		"delete character":     entries("bad\x7fname"),
		"name over its bound":  entries(strings.Repeat("🌊", 64)),
		"name outside UTF-8":   entries("\xff"),
		"broken after a name":  entries("good", "\xff"),
		"another path":         lists(func(out *workspacesvc.ListResult) { out.RelativePath = "other" }),
		"another workspace":    lists(func(out *workspacesvc.ListResult) { out.WorkspaceID = "other" }),
		"identity left behind": lists(func(out *workspacesvc.ListResult) { *out = workspacesvc.ListResult{} }),
	}
	for _, field := range identityFields {
		given["crossed "+field] = lists(func(out *workspacesvc.ListResult) { crossed(out, field) })
	}
	return joined(exchanges(listBody, plain), answered(listBody, given),
		map[string]exchange{
			"answer over the frame": {body: listBody, answer: plain, profile: strings.Repeat("p", ipc.MaxFrameBytes), admissions: 1, calls: 1},
			"the whole workspace":   {body: naming(`"workspaceId":"workspace","relativePath":"."`), answer: plain, admissions: 1, calls: 1},
		},
		refusedBodies(plain, map[string]string{
			"no path":       naming(`"workspaceId":"workspace","relativePath":""`),
			"path left out": naming(`"workspaceId":"workspace"`),
			"a pattern":     naming(`"workspaceId":"workspace","relativePath":".","pattern":"x"`),
		}))
}

func TestListGivesTheRecordedAnswers(t *testing.T) {
	serve := over(desktop.ListMethod)
	matchRecords(t, "list.json", listExchanges(), func(t *testing.T, e exchange) recorded { return e.run(t, serve) })
}
