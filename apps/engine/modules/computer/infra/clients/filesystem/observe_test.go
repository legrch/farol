package filesystem

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestObserveRootInput(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		root client.Root
	}{
		{"nil context", nil, client.Root{}},
		{"cancelled", ctx, client.Root{}},
		{"filesystem root", context.Background(), client.Root{Path: "/", Device: "1", Inode: "2"}},
		{"relative", context.Background(), client.Root{Path: "relative", Device: "1", Inode: "2"}},
		{"invalid identity", context.Background(), client.Root{Path: "/unopened", Device: "x", Inode: "2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ObserveRoot(tc.ctx, tc.root)
			if err == nil || got != (client.Root{}) {
				t.Fatalf("invalid input produced root=%v err=%v", got, err)
			}
		})
	}
}
