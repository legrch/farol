package workspace

import (
	"math"
	"strings"
	"testing"

	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	"github.com/legrch/farol/transport/desktop"
)

var bootstrapBody = naming(`"workspaceId":"workspace","relativeDirectory":"a <b>/🌊"`)

// bootstraps answers with what fill adds to the identity that was asked for.
func bootstraps(fill func(*workspacesvc.BootstrapResult)) answers {
	return func(u *useCases) {
		u.bootstrap = func(q workspacesvc.BootstrapQuery) (*workspacesvc.BootstrapResult, error) {
			out := &workspacesvc.BootstrapResult{OwnerID: q.OwnerID, SessionID: q.SessionID, TaskID: q.TaskID, TaskEpoch: q.TaskEpoch, ParticipantID: q.ParticipantID,
				TurnID: q.TurnID, Generation: q.Generation, CallID: q.CallID, WorkspaceID: q.WorkspaceID, RelativeDirectory: q.RelativeDirectory,
				Root: "/disposable/<a>", ApprovedRoot: workspacesvc.Root{Path: "/disposable/<a>", Device: "18446744073709551615", Inode: "0"},
				Scope: "subtree", Complete: true, Coverage: "selected chain", Consistency: "twice-read", Precedence: "root first"}
			fill(out)
			return out, nil
		}
	}
}

func bootstrapExchanges() map[string]exchange {
	instructions := func(found ...workspacesvc.Instruction) answers {
		return bootstraps(func(out *workspacesvc.BootstrapResult) { out.Instructions = found })
	}
	many := func(count int, path string) []workspacesvc.Instruction {
		found := make([]workspacesvc.Instruction, count)
		for i := range found {
			found[i] = workspacesvc.MissingInstruction{RelativePath: path}
		}
		return found
	}
	read := func(text string) workspacesvc.Instruction {
		return workspacesvc.ReadInstruction{RelativePath: "AGENTS.md", Text: text, Bytes: 4}
	}
	plain := instructions(read("text"))
	given := map[string]answers{
		"read, missing and unavailable": bootstraps(func(out *workspacesvc.BootstrapResult) {
			out.Complete, out.Instructions = false, []workspacesvc.Instruction{
				workspacesvc.ReadInstruction{RelativePath: "AGENTS.md", Text: "🌊 <a> & \u2028\t\n\x01", Bytes: math.MaxUint64},
				workspacesvc.MissingInstruction{RelativePath: "a <b>/AGENTS.md"},
				workspacesvc.UnavailableInstruction{RelativePath: "a <b>/🌊/AGENTS.md", Code: "WORKSPACE_NOT_TEXT"},
			}
		}),
		"empty instruction":       instructions(workspacesvc.ReadInstruction{RelativePath: "AGENTS.md"}),
		"no instructions":         instructions(),
		"an empty list":           instructions([]workspacesvc.Instruction{}...),
		"none and not complete":   bootstraps(func(out *workspacesvc.BootstrapResult) { out.Complete = false }),
		"the most instructions":   instructions(many(33, "AGENTS.md")...),
		"an instruction too many": instructions(many(34, "AGENTS.md")...),
		"longest text":            instructions(read(strings.Repeat("x", 65536))),
		"answer over the frame":   instructions(append(many(32, strings.Repeat("<", 4096)), read(strings.Repeat("\x01", 65536)))...),

		"text over its bound":             instructions(read(strings.Repeat("x", 65537))),
		"text outside UTF-8":              instructions(read("\xff")),
		"read without a path":             instructions(workspacesvc.ReadInstruction{Text: "text", Bytes: 4}),
		"missing without a path":          instructions(workspacesvc.MissingInstruction{}),
		"missing outside UTF-8":           instructions(workspacesvc.MissingInstruction{RelativePath: "\xff"}),
		"unavailable without a path":      instructions(workspacesvc.UnavailableInstruction{Code: "WORKSPACE_NOT_TEXT"}),
		"unavailable with a private code": instructions(workspacesvc.UnavailableInstruction{RelativePath: "AGENTS.md", Code: "PRIVATE_CODE"}),
		"unavailable without a code":      instructions(workspacesvc.UnavailableInstruction{RelativePath: "AGENTS.md"}),
		"an unknown instruction":          instructions(struct{ workspacesvc.Instruction }{}),
		"nothing for an instruction":      instructions(workspacesvc.Instruction(nil)),
		"broken after one":                instructions(read("text"), workspacesvc.MissingInstruction{}),

		"another scope":              bootstraps(func(out *workspacesvc.BootstrapResult) { out.Scope = "exact" }),
		"no root":                    bootstraps(func(out *workspacesvc.BootstrapResult) { out.Root = "" }),
		"no coverage":                bootstraps(func(out *workspacesvc.BootstrapResult) { out.Coverage = "" }),
		"consistency over its bound": bootstraps(func(out *workspacesvc.BootstrapResult) { out.Consistency = strings.Repeat("x", 4097) }),
		"precedence outside UTF-8":   bootstraps(func(out *workspacesvc.BootstrapResult) { out.Precedence = "\xff" }),
		"another folder":             bootstraps(func(out *workspacesvc.BootstrapResult) { out.RelativeDirectory = "other" }),
		"another workspace":          bootstraps(func(out *workspacesvc.BootstrapResult) { out.WorkspaceID = "other" }),
		"identity left behind":       bootstraps(func(out *workspacesvc.BootstrapResult) { *out = workspacesvc.BootstrapResult{} }),
	}
	for name, root := range brokenRoots() {
		given[name] = bootstraps(func(out *workspacesvc.BootstrapResult) { out.ApprovedRoot = root })
	}
	for _, field := range identityFields {
		given["crossed "+field] = bootstraps(func(out *workspacesvc.BootstrapResult) { crossed(out, field) })
	}
	return leavingAtAdmission(joined(exchanges(bootstrapBody, plain), answered(bootstrapBody, given), refusedBodies(plain, map[string]string{
		"no folder":       naming(`"workspaceId":"workspace","relativeDirectory":""`),
		"folder left out": naming(`"workspaceId":"workspace"`),
		"a path":          naming(`"workspaceId":"workspace","relativeDirectory":".","relativePath":"."`),
	}), map[string]exchange{
		"request ID outside the wire": {body: bootstrapBody, answer: plain, request: "bad id"},
		"profile outside the wire":    {body: bootstrapBody, answer: plain, profile: "bad profile"},
	}))
}

func TestBootstrapGivesTheRecordedAnswers(t *testing.T) {
	serve := over(desktop.BootstrapMethod)
	matchRecords(t, "bootstrap.json", bootstrapExchanges(), func(t *testing.T, e exchange) recorded { return e.run(t, serve) })
}
