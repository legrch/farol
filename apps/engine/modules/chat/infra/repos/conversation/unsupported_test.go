//go:build !darwin && !linux

package conversation

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestUnsupportedSavesNothing(t *testing.T) {
	r, ctx := &Repository{}, context.Background()
	if record, err := r.Load(ctx); record != nil || err == nil {
		t.Fatal(record, err)
	}
	if r.Save(ctx, conversation.Record{}) != "refused" || r.Clear(ctx) != "refused" {
		t.Fatal("an unsupported system claims a write")
	}
}
