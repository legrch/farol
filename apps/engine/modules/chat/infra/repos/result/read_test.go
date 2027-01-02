package result

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestDurableResultExactPublicationHistoricalReadAndLiveDuplicates(t *testing.T) {
	n, s, _ := durableFixture(t, TextLimits())
	q := conversationResultFixture()
	expected := append([]byte(nil), q.Payload...)
	r, err := n.RetainResult(context.Background(), q)
	if err != nil || !r.Publication.Valid() || r.Binding != q.Binding || r.Conversation != q.Conversation || r.Bytes != len(expected) {
		t.Fatal("bad publication", err)
	}
	raw := s.files[resultKey(q)]
	rec, err := decodeResult(raw)
	if err != nil || resultPublication(rec, raw) != r.Publication {
		t.Fatal("publication does not cover exact bytes", err)
	}
	q.Payload[0] = 'X'
	read, err := n.ReadResult(context.Background(), resultReadFixture(r))
	if err != nil || !bytes.Equal(read.Payload, expected) || read.Conversation != q.Conversation {
		t.Fatal("copy/metadata lost", err)
	}
	read.Payload[0] = 'Y'
	read.Conversation.ProviderReplyID = "changed"
	q.Payload = expected
	duplicate, err := n.RetainResult(context.Background(), q)
	if err != nil || *duplicate != *r || s.appendCalls != 1 {
		t.Fatal("live duplicate wrote", err)
	}
	r.Bytes = 0
	again, err := n.RetainResult(context.Background(), q)
	if err != nil || again.Bytes != len(expected) {
		t.Fatal("receipt alias", err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	nextScope := scopeFixture()
	nextScope.BackendGeneration = "successor"
	next := reopenFixture(t, n, s, nextScope)
	old, err := next.ReadResult(context.Background(), resultReadFixture(again))
	if err != nil || old.Binding != q.Binding || old.Conversation != q.Conversation || !bytes.Equal(old.Payload, expected) {
		t.Fatal("original backend historical read lost", err)
	}
	if _, err := next.RetainResult(context.Background(), q); !errors.Is(err, Mismatch) {
		t.Fatal("old scope retained", err)
	}
	sameScope := reopenFixture(t, n, s, scopeFixture())
	if _, err := sameScope.RetainResult(context.Background(), q); !errors.Is(err, Unknown) || s.poisonCalls != 1 {
		t.Fatal("loaded bytes became successful retry", err)
	}
}

func TestDurableResultFinalReadbackMustStillContainExactPublication(t *testing.T) {
	for _, kind := range []string{"removed", "changed"} {
		t.Run(kind, func(t *testing.T) {
			n, s, _ := durableFixture(t, TextLimits())
			// Drop/change the successful immediate readback before the final scan. A
			// valid scan of an empty or different inventory cannot attest our record.
			s.afterRead = func(key string) {
				s.afterRead = nil
				if kind == "removed" {
					delete(s.files, key)
				} else {
					r, err := decodeResult(s.files[key])
					if err != nil {
						t.Fatal(err)
					}
					r.Request.Payload = []byte("changed-after-readback")
					s.files[key], err = encodeResult(r)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if r, err := n.RetainResult(context.Background(), requestFixture()); r != nil || !errors.Is(err, Unknown) || s.poisonCalls != 1 {
				t.Fatal("final scan promoted absent/different publication", err)
			}
		})
	}
}
