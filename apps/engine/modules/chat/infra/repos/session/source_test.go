//go:build darwin || linux

package session

import (
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/tests/support/retained"
)

func TestReadsTheExactSource(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	kept := original(asked)
	laid(t, disk.Keyed(s.layout.Originals(binding), asked.OperationID), retained.Original(kept))
	got, err := s.FindOriginal(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: asked.OperationID,
	})
	found := got != nil
	check(t, err)
	if !found || string(session.Encode(retained.OriginalValue(*got))) != string(session.Encode(retained.OriginalValue(kept))) {
		t.Error(found)
	}
	_, err = s.FindOriginal(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: strings.Repeat("x", 161),
	})
	refusal(t, err, "CONTEXT_SOURCE_ID_INVALID")
}

func TestReadsAndDeletesAKeptSummary(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	summary := session.Summary{
		OperationID:         "operation-1",
		Binding:             binding,
		ProviderOperationID: "provider-1",
		SourceCursor:        "cursor-1",
		Content:             content("  trimmed  "),
	}
	laid(t, disk.Keyed(s.layout.Summaries(binding), "operation-1"), retained.Summary(summary))
	got, err := opened(t, dir).FindSummary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "operation-1",
	})
	found := got != nil
	check(t, err)
	if !found || got.Content.Goal != "trimmed" {
		t.Errorf("%v %q", found, got.Content.Goal)
	}
	check(t, s.DeleteSummary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "operation-1",
	}))
	check(t, s.DeleteSummary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "operation-1",
	}))
	if storedSummary, err := s.FindSummary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "operation-1",
	}); storedSummary != nil || err != nil {
		t.Error(storedSummary != nil, err)
	}
	_, err = s.FindSummary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "",
	})
	refusal(t, err, "CONTEXT_SUMMARY_ID_INVALID")
	refusal(t, s.DeleteSummary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "",
	}), "CONTEXT_SUMMARY_ID_INVALID")
}
