package filesystem

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func TestObserveRootInput(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		root workspace.Root
	}{
		{"nil context", nil, workspace.Root{}},
		{"cancelled", ctx, workspace.Root{}},
		{"filesystem root", context.Background(), workspace.Root{
			Path:   "/",
			Device: "1",
			Inode:  "2",
		}},
		{"relative", context.Background(), workspace.Root{
			Path:   "relative",
			Device: "1",
			Inode:  "2",
		}},
		{"invalid identity", context.Background(), workspace.Root{
			Path:   "/unopened",
			Device: "x",
			Inode:  "2",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ObserveRoot(tc.ctx, tc.root)
			if err == nil || got != (workspace.Root{}) {
				t.Fatalf("invalid input produced root=%v err=%v", got, err)
			}
		})
	}
}
