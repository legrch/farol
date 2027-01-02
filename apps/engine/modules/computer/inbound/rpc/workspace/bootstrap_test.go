package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var bootstrapBody = naming(`"workspaceId":"workspace","relativeDirectory":"a <b>/🌊"`)

// bootstraps answers with what fill adds to a plain answer.
func bootstraps(fill func(*workspacesvc.BootstrapWorkspaceResult)) answers {
	return func(u *useCases) {
		u.bootstrap = func(workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error) {
			out := &workspacesvc.BootstrapWorkspaceResult{
				Root: "/disposable/<a>",
				ApprovedRoot: workspace.Root{
					Path:   "/disposable/<a>",
					Device: "18446744073709551615",
					Inode:  "0",
				},
				Scope:       "subtree",
				Complete:    true,
				Coverage:    "selected chain",
				Consistency: "twice-read",
				Precedence:  "root first",
			}
			fill(out)
			return out, nil
		}
	}
}

func bootstrapExchanges() map[string]exchange {
	instructions := func(found ...workspacesvc.Instruction) answers {
		return bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) { out.Instructions = found })
	}
	many := func(count int, path string) []workspacesvc.Instruction {
		found := make([]workspacesvc.Instruction, count)
		for i := range found {
			found[i] = workspacesvc.MissingInstruction{RelativePath: path}
		}
		return found
	}
	read := func(text string) workspacesvc.Instruction {
		return workspacesvc.ReadInstruction{
			RelativePath: "AGENTS.md",
			Text:         text,
			Bytes:        4,
		}
	}
	plain := instructions(read("text"))
	given := map[string]answers{
		"read, missing and unavailable": bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) {
			out.Complete, out.Instructions = false, []workspacesvc.Instruction{
				workspacesvc.ReadInstruction{RelativePath: "AGENTS.md", Text: "🌊 <a> & \u2028\t\n\x01", Bytes: math.MaxUint64},
				workspacesvc.MissingInstruction{RelativePath: "a <b>/AGENTS.md"},
				workspacesvc.UnavailableInstruction{RelativePath: "a <b>/🌊/AGENTS.md", Code: "WORKSPACE_NOT_TEXT"},
			}
		}),
		"empty instruction":       instructions(workspacesvc.ReadInstruction{RelativePath: "AGENTS.md"}),
		"no instructions":         instructions(),
		"an empty list":           instructions([]workspacesvc.Instruction{}...),
		"none and not complete":   bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) { out.Complete = false }),
		"the most instructions":   instructions(many(33, "AGENTS.md")...),
		"an instruction too many": instructions(many(34, "AGENTS.md")...),
		"longest text":            instructions(read(strings.Repeat("x", 65536))),
		"answer over the frame":   instructions(append(many(32, strings.Repeat("<", 4096)), read(strings.Repeat("\x01", 65536)))...),

		"text over its bound": instructions(read(strings.Repeat("x", 65537))),
		"text outside UTF-8":  instructions(read("\xff")),
		"read without a path": instructions(workspacesvc.ReadInstruction{
			Text:  "text",
			Bytes: 4,
		}),
		"missing without a path":     instructions(workspacesvc.MissingInstruction{}),
		"missing outside UTF-8":      instructions(workspacesvc.MissingInstruction{RelativePath: "\xff"}),
		"unavailable without a path": instructions(workspacesvc.UnavailableInstruction{Code: "WORKSPACE_NOT_TEXT"}),
		"unavailable with a private code": instructions(workspacesvc.UnavailableInstruction{
			RelativePath: "AGENTS.md",
			Code:         "PRIVATE_CODE",
		}),
		"unavailable without a code": instructions(workspacesvc.UnavailableInstruction{RelativePath: "AGENTS.md"}),
		"an unknown instruction": instructions(struct {
			workspacesvc.Instruction
		}{}),
		"nothing for an instruction": instructions(workspacesvc.Instruction(nil)),
		"broken after one":           instructions(read("text"), workspacesvc.MissingInstruction{}),

		"another scope":              bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) { out.Scope = "exact" }),
		"no root":                    bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) { out.Root = "" }),
		"no coverage":                bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) { out.Coverage = "" }),
		"consistency over its bound": bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) { out.Consistency = strings.Repeat("x", 4097) }),
		"precedence outside UTF-8":   bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) { out.Precedence = "\xff" }),
	}
	for name, root := range brokenRoots() {
		given[name] = bootstraps(func(out *workspacesvc.BootstrapWorkspaceResult) { out.ApprovedRoot = root })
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
	serve := over(Bootstrap(opened(t)))
	matchRecords(t, "bootstrap.json", bootstrapExchanges(), func(t *testing.T, e exchange) recorded { return e.run(t, serve) })
}

// The use case is asked for exactly what the body named.
func TestBootstrapAsksTheUseCaseForTheWholeRequest(t *testing.T) {
	var asked workspacesvc.BootstrapWorkspaceQuery
	use := &useCases{bootstrap: func(query workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error) {
		asked = query
		return nil, errors.New("asked")
	}}
	over(Bootstrap(opened(t)))(func(context.Context) (workspaces, error) { return use, nil }, testPeer).
		Handle(context.Background(), envelope.Request{
			RequestID: "request",
			Body:      json.RawMessage(bootstrapBody),
		})
	if want := (workspacesvc.BootstrapWorkspaceQuery{
		Expected:          testBinding,
		WorkspaceID:       "workspace",
		RelativeDirectory: "a <b>/🌊",
	}); asked != want {
		t.Fatalf("asked %+v", asked)
	}
}

// The variants are closed on both sides of the contract.
func TestOnlyAPublishedInstructionIsShown(t *testing.T) {
	for _, entry := range []workspacesvc.Instruction{nil, (*workspacesvc.ReadInstruction)(nil), &workspacesvc.MissingInstruction{RelativePath: "AGENTS.md"}, struct {
		workspacesvc.Instruction
	}{},
		workspacesvc.ReadInstruction{
			RelativePath: "AGENTS.md",
			Text:         "\xff",
		}, workspacesvc.MissingInstruction{RelativePath: "\xff"}, workspacesvc.UnavailableInstruction{
			RelativePath: "AGENTS.md",
			Code:         "\xff",
		}} {
		if mapped, err := instruction(entry); mapped != nil || err == nil {
			t.Errorf("%T became %v", entry, mapped)
		}
	}
	for name, entry := range map[string]*computerv1.Instruction{
		"nothing":          nil,
		"no outcome":       {},
		"an empty outcome": {Outcome: &computerv1.Instruction_Read{}},
	} {
		if shown, err := instructionResult(entry); shown != nil || err == nil {
			t.Errorf("%s became %v", name, shown)
		}
	}
}
