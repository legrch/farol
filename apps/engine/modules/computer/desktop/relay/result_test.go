package relay

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
)

type foreign struct{ capability.RelayOperation }

func TestMutationResultRefusesAnAnswerOfAnotherAttempt(t *testing.T) {
	before := strings.Repeat("a", 64)
	write := mutationct.Write{RelativePath: "note.md", Content: "test"}
	guarded := mutationct.Write{RelativePath: "note.md", Content: "test", ExpectedSHA256: &before}
	edit := mutationct.Edit{RelativePath: "note.md", ExpectedSHA256: before, Edits: []mutationct.TextEdit{{OldText: "a", NewText: "b"}}}
	removal := mutationct.Edit{RelativePath: "note.md", ExpectedSHA256: before, Edits: []mutationct.TextEdit{{OldText: "a"}}}
	const emptied = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	editReceipt := func(r *mutationct.ExecuteResponse) {
		r.Receipt.Operation, r.Receipt.Replacements = "edit", 1
		r.Receipt.Bytes, r.Receipt.AfterSHA256 = 3, strings.Repeat("e", 64)
		value := before
		r.Receipt.BeforeSHA256 = &value
	}
	failed := func(code string) func(*mutationct.ExecuteResponse) {
		return func(r *mutationct.ExecuteResponse) {
			r.Phase, r.Receipt = "failed", nil
			r.Failure = &mutationct.OutcomeFailure{Code: code, Source: "native-workspace", Retry: "never"}
		}
	}
	then := func(a, b func(*mutationct.ExecuteResponse)) func(*mutationct.ExecuteResponse) {
		return func(r *mutationct.ExecuteResponse) { a(r); b(r) }
	}
	accepted := map[string]struct {
		action mutationct.Operation
		change func(*mutationct.ExecuteResponse)
	}{
		"write":             {write, func(*mutationct.ExecuteResponse) {}},
		"edit":              {edit, editReceipt},
		"edited to nothing": {removal, then(editReceipt, func(r *mutationct.ExecuteResponse) { r.Receipt.Bytes, r.Receipt.AfterSHA256 = 0, emptied })},
		"guarded":           {guarded, func(r *mutationct.ExecuteResponse) { value := before; r.Receipt.BeforeSHA256 = &value }},
		"failed":            {write, failed("WORKSPACE_MUTATION_CONFLICT")},
		"unknown":           {write, then(failed("WORKSPACE_MUTATION_OUTCOME_UNKNOWN"), func(r *mutationct.ExecuteResponse) { r.Phase = "outcome_unknown" })},
	}
	for name, c := range accepted {
		attempted, answered := written(c.action)
		c.change(answered.Response)
		out, err := mutationResult(attempted, answered)
		if err != nil || out.Phase != answered.Response.Phase || out.Generation != "2" {
			t.Fatal(name, err)
		}
		if out.Receipt != nil && out.Receipt.BeforeSHA256 != nil && out.Receipt.BeforeSHA256 == answered.Response.Receipt.BeforeSHA256 {
			t.Fatal(name, "shared hash")
		}
	}
	type change = func(*mutationct.ExecuteResponse)
	for name, c := range map[string]struct {
		action mutationct.Operation
		change change
	}{
		"operation":         {write, func(r *mutationct.ExecuteResponse) { r.OperationID = "x" }},
		"workspace":         {write, func(r *mutationct.ExecuteResponse) { r.WorkspaceID = "x" }},
		"call":              {write, func(r *mutationct.ExecuteResponse) { r.CallID = "x" }},
		"turn":              {write, func(r *mutationct.ExecuteResponse) { r.TurnID = "x" }},
		"generation":        {write, func(r *mutationct.ExecuteResponse) { r.Generation++ }},
		"no receipt":        {write, func(r *mutationct.ExecuteResponse) { r.Receipt = nil }},
		"receipt and fail":  {write, func(r *mutationct.ExecuteResponse) { r.Failure = &mutationct.OutcomeFailure{Retry: "never"} }},
		"write replaced":    {write, func(r *mutationct.ExecuteResponse) { r.Receipt.Replacements = 1 }},
		"edit unreplaced":   {edit, then(editReceipt, func(r *mutationct.ExecuteResponse) { r.Receipt.Replacements = 0 })},
		"edit over limit":   {edit, then(editReceipt, func(r *mutationct.ExecuteResponse) { r.Receipt.Replacements = 257 })},
		"edit count":        {edit, then(editReceipt, func(r *mutationct.ExecuteResponse) { r.Receipt.Replacements = 2 })},
		"edit too small":    {edit, then(editReceipt, func(r *mutationct.ExecuteResponse) { r.Receipt.Bytes = 0; r.Receipt.AfterSHA256 = emptied })},
		"edit empty hash":   {edit, then(editReceipt, func(r *mutationct.ExecuteResponse) { r.Receipt.AfterSHA256 = emptied })},
		"edit lost content": {removal, then(editReceipt, func(r *mutationct.ExecuteResponse) { r.Receipt.Bytes = 0 })},
		"edit size":         {edit, then(editReceipt, func(r *mutationct.ExecuteResponse) { r.Receipt.Bytes = 8*1024*1024 + 1 })},
		"write count":       {write, func(r *mutationct.ExecuteResponse) { r.Receipt.Bytes = 3 }},
		"write hash":        {write, func(r *mutationct.ExecuteResponse) { r.Receipt.AfterSHA256 = before }},
		"removal":           {mutationct.Remove{RelativePath: "note.md"}, func(*mutationct.ExecuteResponse) {}},
		"kind":              {write, func(r *mutationct.ExecuteResponse) { r.Receipt.Operation = "edit" }},
		"path":              {write, func(r *mutationct.ExecuteResponse) { r.Receipt.RelativePath = "other.md" }},
		"bytes":             {write, func(r *mutationct.ExecuteResponse) { r.Receipt.Bytes = 8*1024*1024 + 1 }},
		"missing preimage":  {guarded, func(*mutationct.ExecuteResponse) {}},
		"invented preimage": {write, func(r *mutationct.ExecuteResponse) { value := before; r.Receipt.BeforeSHA256 = &value }},
		"other preimage":    {guarded, func(r *mutationct.ExecuteResponse) { value := strings.Repeat("b", 64); r.Receipt.BeforeSHA256 = &value }},
		"wire":              {write, func(r *mutationct.ExecuteResponse) { r.Receipt.AfterSHA256 = "bad" }},
		"no failure":        {write, then(failed("X"), func(r *mutationct.ExecuteResponse) { r.Failure = nil })},
		"failure with value": {write, func(r *mutationct.ExecuteResponse) {
			r.Phase, r.Failure = "failed", &mutationct.OutcomeFailure{Retry: "never"}
		}},
		"retry":             {write, then(failed("WORKSPACE_MUTATION_CONFLICT"), func(r *mutationct.ExecuteResponse) { r.Failure.Retry = "safe" })},
		"unknown as failed": {write, failed("WORKSPACE_MUTATION_OUTCOME_UNKNOWN")},
		"failed as unknown": {write, then(failed("WORKSPACE_MUTATION_CONFLICT"), func(r *mutationct.ExecuteResponse) { r.Phase = "outcome_unknown" })},
		"phase":             {write, func(r *mutationct.ExecuteResponse) { r.Phase = "pending" }},
	} {
		attempted, answered := written(c.action)
		c.change(answered.Response)
		if out, err := mutationResult(attempted, answered); out != nil || err == nil || err.Error() != "chat_computer_mutation_result_crossed" {
			t.Fatal(name, out, err)
		}
	}
	attempted, answered := written(write)
	for _, c := range []struct {
		operation capability.RelayOperation
		outcome   capability.RelayOutcome
	}{{nil, answered}, {foreign{}, answered}, {(*Operation)(nil), answered}, {attempted, nil}, {attempted, Outcome{}}} {
		if out, err := mutationResult(c.operation, c.outcome); out != nil || err == nil {
			t.Fatal("unanswered attempt mapped")
		}
	}
}
