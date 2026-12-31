package result

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

func TestRetiredNamesAreOnlyExactRetiredChatChildren(t *testing.T) {
	const name = "chat-retired-11111111-1111-4111-8111-11111111abcf"
	if !retiredName(name) {
		t.Fatal("canonical retired child refused")
	}
	for _, other := range []string{"chat", name + "0", name[:len(name)-1], "chat-retiree" + name[len("chat-retired"):], strings.Replace(name, "-4111-", "a4111-", 1), strings.Replace(name, "abcf", "ABCF", 1), strings.Replace(name, "abcf", "abcg", 1), strings.Replace(name, "1111", "-111", 1)} {
		if retiredName(other) {
			t.Error("foreign child admitted:", other)
		}
	}
}

func TestRetiredKeyIsStableAndNamespaced(t *testing.T) {
	const name = "chat-retired-11111111-1111-4111-8111-111111111111"
	key := strings.Repeat("a", 64)
	got := retiredKey(name, key)
	// The released cursor grammar: a change here orphans a client's cursor.
	if got != "9e5ec54741273ac2aec00cc53e590687067555265a4cae44c845a997fe3712ee" || !digest.Valid(got) {
		t.Fatal("aggregate key changed", got)
	}
	if retiredKey(name[:len(name)-1]+"2", key) == got {
		t.Fatal("two namespaces share one key")
	}
}

func TestRetiredArchiveRefusesUnownedObservations(t *testing.T) {
	a := NewRetiredArchive(Root{ProfileID: "profile"})
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if !a.valid(ctx, "profile", "owner") {
		t.Fatal("owned observation refused")
	}
	var absent *RetiredArchive
	if absent.valid(ctx, "profile", "owner") || a.valid(nil, "profile", "owner") || a.valid(cancelled, "profile", "owner") || a.valid(ctx, "other", "owner") || a.valid(ctx, "profile", "") || NewRetiredArchive(Root{}).valid(ctx, "", "owner") {
		t.Fatal("unowned observation admitted")
	}
}
