package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func roundTripOriginal(v any, b session.Binding) ([]byte, error) {
	o, err := DecodeOriginal(v, b)
	if err != nil {
		return nil, err
	}
	return retained.Original(o), nil
}

func looseOriginal(value any) session.Original {
	f := members(value)
	history, _ := f["history"].([]any)
	return session.Original{
		OperationID: str(f["operationId"]), Binding: looseBinding(f["binding"]),
		Source: session.Source(str(f["source"])), SourceBoundary: str(f["sourceBoundary"]),
		Variant: session.Variant(str(f["variant"])), History: history,
	}
}

// deep is a history whose own record is depth values deep: the record, its
// member and the history array are three of them.
func deep(depth int) []any {
	var value any = []any{}
	for range depth - 4 {
		value = []any{value}
	}
	return []any{value}
}

func deepOriginal(t *testing.T, history []any) session.Original {
	t.Helper()
	original := looseOriginal(parsed(t, section(t, rows(t, "tree"), "inputs")[0]["source"]))
	original.History = history
	return original
}

// One bound holds on the whole record with its wrappers: what is read at it, and
// what a publication never writes past it.
func TestARecordNestsNoDeeperThanItIsRead(t *testing.T) {
	const bound = 10000
	at := deepOriginal(t, deep(bound))
	data := retained.Original(at)
	value, ok := codec.Parse(data)
	if !ok {
		t.Fatal("a record at the bound does not read")
	}
	if _, err := DecodeOriginal(value, at.Binding); err != nil {
		t.Fatal(err)
	}
	// A publication wraps the same history in two more values.
	publication := func(history []any) Publication {
		p, _, err := DecodePublication(parsed(t, publicationRow(t)), recordBinding(t), contentBudget)
		if err != nil {
			t.Fatal(err)
		}
		p.Expected.Source.History = history
		p.Expected.SourceSHA256 = Digest(originalValue(p.Expected.Source))
		return p
	}
	data, _, err := EncodePublication(publication(deep(bound-2)), contentBudget)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := codec.Parse(data); !ok {
		t.Fatal("a publication at the bound does not read")
	}
	if data, _, err := EncodePublication(publication(deep(bound-1)), contentBudget); err != publicationInvalid || data != nil {
		t.Errorf("publication past the bound: %v", err)
	}
}
