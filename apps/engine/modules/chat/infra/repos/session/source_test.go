//go:build darwin || linux

package session

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestKeepsTheExactSourceAndRejectsReplacement(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	kept := original(asked)
	check(t, s.PutSource(ctx, kept))
	check(t, s.PutSource(ctx, kept))
	changed := kept
	changed.History = []any{"changed"}
	refusal(t, s.PutSource(ctx, changed), "CONTEXT_SOURCE_ID_CONFLICT")
	got, found, err := opened(t, dir).Source(ctx, binding, asked.OperationID)
	check(t, err)
	if !found || string(session.Encode(originalValue(got))) != string(session.Encode(originalValue(kept))) {
		t.Error(found)
	}
	_, _, err = s.Source(ctx, binding, strings.Repeat("x", 161))
	refusal(t, err, "CONTEXT_SOURCE_ID_INVALID")
}

func TestRejectsAnOverBudgetSourceBeforeWritingIt(t *testing.T) {
	s := opened(t, root(t), func(l *Limits) { l.Original = 512 })
	large := original(asked)
	large.History = []any{strings.Repeat("x", 4096)}
	refusal(t, s.PutSource(ctx, large), "CONTEXT_SOURCE_OVERSIZED")
	if got := matching(files(t, s.layout.Root), "sources/"); len(got) != 0 {
		t.Errorf("wrote %v", got)
	}
}

// An answer of done for a record that was already there makes it durable
// first.
func TestAnIdenticalRecordIsMadeDurableBeforeDone(t *testing.T) {
	s := opened(t, root(t))
	kept := original(asked)
	check(t, s.PutSource(ctx, kept))
	s.disk.around = func(step string, do func() error) error {
		if step == "parent" {
			return errors.New("no sync")
		}
		return do()
	}
	doubt(t, s.PutSource(ctx, kept), "no sync")
}

func TestASourceWrittenMeanwhileIsComparedNotReplaced(t *testing.T) {
	s := opened(t, root(t))
	other := original(asked)
	other.History = []any{"theirs"}
	s.disk.around = func(step string, do func() error) error {
		if step == "publish" {
			s.disk.around = nil
			check(t, opened(t, s.layout.Root).PutSource(ctx, other))
		}
		return do()
	}
	refusal(t, s.PutSource(ctx, original(asked)), "CONTEXT_SOURCE_ID_CONFLICT")
}

func TestASourceOnlyInputMayBeRemoved(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.DeleteSource(ctx, binding, asked.OperationID))
	check(t, s.PutSource(ctx, original(asked)))
	check(t, s.DeleteSource(ctx, binding, asked.OperationID))
	if _, found, err := s.Source(ctx, binding, asked.OperationID); found || err != nil {
		t.Error(found, err)
	}
	refusal(t, s.DeleteSource(ctx, binding, ""), "CONTEXT_SOURCE_ID_INVALID")
}

func TestKeepsTheSourceOfAnOperationThatIsNotProvenOver(t *testing.T) {
	s := opened(t, root(t))
	f := admit(t, s, asked)
	// An admission is enough to retain it, before any publication intent.
	f.release()
	refusal(t, s.DeleteSource(ctx, binding, asked.OperationID), "CONTEXT_PUBLICATION_SOURCE_RETAINED")
	done := opened(t, root(t))
	cycle(t, done, 1)
	check(t, done.DeleteSource(ctx, binding, "operation-1"))
}

func TestKeepsOneCompletedSummaryForObservation(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	summary := Summary{OperationID: "operation-1", Binding: binding, ProviderOperationID: "provider-1", SourceCursor: "cursor-1", Content: content("  trimmed  ")}
	check(t, s.PutSummary(ctx, summary))
	check(t, s.PutSummary(ctx, summary))
	changed := summary
	changed.SourceCursor = "cursor-2"
	refusal(t, s.PutSummary(ctx, changed), "CONTEXT_SUMMARY_ID_CONFLICT")
	got, found, err := opened(t, dir).Summary(ctx, binding, "operation-1")
	check(t, err)
	if !found || got.Content.Goal != "trimmed" {
		t.Errorf("%v %q", found, got.Content.Goal)
	}
	refusal(t, s.PutSummary(ctx, Summary{}), "CONTEXT_SUMMARY_INVALID")
	check(t, s.DeleteSummary(ctx, binding, "operation-1"))
	check(t, s.DeleteSummary(ctx, binding, "operation-1"))
	if _, found, err := s.Summary(ctx, binding, "operation-1"); found || err != nil {
		t.Error(found, err)
	}
	_, _, err = s.Summary(ctx, binding, "")
	refusal(t, err, "CONTEXT_SUMMARY_ID_INVALID")
	refusal(t, s.DeleteSummary(ctx, binding, ""), "CONTEXT_SUMMARY_ID_INVALID")
}
