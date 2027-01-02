//go:build darwin || linux

package session

import (
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func TestReadsTheExactSource(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	kept := original(asked)
	laid(t, Keyed(s.layout.Originals(binding), asked.OperationID), retained.Original(kept))
	got, found, err := s.Source(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: asked.OperationID,
	})
	check(t, err)
	if !found || string(session.Encode(originalValue(got))) != string(session.Encode(originalValue(kept))) {
		t.Error(found)
	}
	_, _, err = s.Source(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: strings.Repeat("x", 161),
	})
	refusal(t, err, "CONTEXT_SOURCE_ID_INVALID")
}

func TestReadsAndDeletesAKeptSummary(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	summary := Summary{
		OperationID:         "operation-1",
		Binding:             binding,
		ProviderOperationID: "provider-1",
		SourceCursor:        "cursor-1",
		Content:             content("  trimmed  "),
	}
	laid(t, Keyed(s.layout.Summaries(binding), "operation-1"), retained.Summary(summary))
	got, found, err := opened(t, dir).Summary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "operation-1",
	})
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
	if _, found, err := s.Summary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "operation-1",
	}); found || err != nil {
		t.Error(found, err)
	}
	_, _, err = s.Summary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "",
	})
	refusal(t, err, "CONTEXT_SUMMARY_ID_INVALID")
	refusal(t, s.DeleteSummary(ctx, repoport.TraceParams{
		Binding:     binding,
		OperationID: "",
	}), "CONTEXT_SUMMARY_ID_INVALID")
}
