package workspace

import (
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

var searchBody = naming(`"workspaceId":"workspace","relativePath":"folder","pattern":"<a> & 🌊"`)

// finds answers with what fill adds to the identity that was asked for.
func finds(fill func(*workspacesvc.SearchResult)) answers {
	return func(u *useCases) {
		u.search = func(q workspacesvc.SearchQuery) (*workspacesvc.SearchResult, error) {
			out := &workspacesvc.SearchResult{OwnerID: q.OwnerID, SessionID: q.SessionID, TaskID: q.TaskID, TaskEpoch: q.TaskEpoch, ParticipantID: q.ParticipantID,
				TurnID: q.TurnID, Generation: q.Generation, CallID: q.CallID, WorkspaceID: q.WorkspaceID, RelativePath: q.RelativePath}
			fill(out)
			return out, nil
		}
	}
}

func searchExchanges() map[string]exchange {
	matches := func(found ...workspacesvc.SearchMatch) answers {
		return finds(func(out *workspacesvc.SearchResult) { out.Matches = found })
	}
	at := func(path string) answers { return matches(workspacesvc.SearchMatch{Path: path, Line: 1, Text: "text"}) }
	says := func(text string) answers {
		return matches(workspacesvc.SearchMatch{Path: "folder/file", Line: 1, Text: text})
	}
	many := func(count int, path, text string) answers {
		found := make([]workspacesvc.SearchMatch, count)
		for i := range found {
			found[i] = workspacesvc.SearchMatch{Path: "folder/" + path, Line: uint64(i + 1), Text: text}
		}
		return matches(found...)
	}
	plain := at("folder/file")
	given := map[string]answers{
		"matches": matches(
			workspacesvc.SearchMatch{Path: "folder/日本語 with spaces.md", Line: 9007199254740991, Text: "🌊\t<a> & \"b\"\u2028", Truncated: true},
			workspacesvc.SearchMatch{Path: "folder", Line: 1},
			workspacesvc.SearchMatch{Path: "folder", Line: 1},
		),
		"no matches":    matches(),
		"an empty list": matches([]workspacesvc.SearchMatch{}...),
		"limited": finds(func(out *workspacesvc.SearchResult) {
			out.Matches, out.ResultLimited = []workspacesvc.SearchMatch{{Path: "folder/file", Line: 2, Text: "text"}}, true
		}),
		"scan limited": finds(func(out *workspacesvc.SearchResult) {
			out.ScanLimited, out.Unshown = true, store.Unshown{TooLarge: 2, NotText: 1, StoppedEarly: true}
		}),
		"the most matches":      many(100, "file", "text"),
		"a match too many":      many(101, "file", "text"),
		"answer over the frame": many(100, strings.Repeat("<", 4000), strings.Repeat("<", 500)),
		"longest text":          says(strings.Repeat("🌊", 500)),
		"timeout":               failing(authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "native-workspace")),
		"timeout elsewhere":     failing(authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "contract")),

		"path outside":           at("../private"),
		"path above":             at("folder/../private"),
		"path from the root":     at("/folder/file"),
		"path in another folder": at("other/file"),
		"path beside the folder": at("folder2/file"),
		"this folder":            at("folder/."),
		"no path given":          at(""),
		"path to a folder":       at("folder/"),
		"path with a backslash":  at(`folder/a\b`),
		"path with a control":    at("folder/a\tb"),
		"path over its bound":    at("folder/" + strings.Repeat("x", 4090)),
		"path outside UTF-8":     at("folder/\xff"),
		"no line":                matches(workspacesvc.SearchMatch{Path: "folder/file"}),
		"line past its range":    matches(workspacesvc.SearchMatch{Path: "folder/file", Line: 9007199254740992}),
		"text over its bound":    says(strings.Repeat("x", 501)),
		"text of two lines":      says("bad\nline"),
		"text with a delete":     says("bad\x7ftext"),
		"text outside UTF-8":     says("\xff"),
		"broken after a match":   matches(workspacesvc.SearchMatch{Path: "folder/file", Line: 1}, workspacesvc.SearchMatch{Path: "folder/file"}),
		"another path":           finds(func(out *workspacesvc.SearchResult) { out.RelativePath = "other" }),
		"another workspace":      finds(func(out *workspacesvc.SearchResult) { out.WorkspaceID = "other" }),
		"identity left behind":   finds(func(out *workspacesvc.SearchResult) { *out = workspacesvc.SearchResult{} }),
	}
	for _, field := range identityFields {
		given["crossed "+field] = finds(func(out *workspacesvc.SearchResult) { crossed(out, field) })
	}
	return joined(exchanges(searchBody, plain), answered(searchBody, given),
		answered(naming(`"workspaceId":"workspace","relativePath":".","pattern":"x"`), map[string]answers{
			"anywhere in the workspace": at("any/file"),
			"outside the workspace":     at("../file"),
		}),
		refusedBodies(plain, map[string]string{
			"no path":          naming(`"workspaceId":"workspace","relativePath":"","pattern":"x"`),
			"no pattern":       naming(`"workspaceId":"workspace","relativePath":".","pattern":""`),
			"pattern left out": naming(`"workspaceId":"workspace","relativePath":"."`),
		}))
}

func TestSearchGivesTheRecordedAnswers(t *testing.T) {
	serve := over(desktop.SearchMethod)
	matchRecords(t, "search.json", searchExchanges(), func(t *testing.T, e exchange) recorded { return e.run(t, serve) })
}
