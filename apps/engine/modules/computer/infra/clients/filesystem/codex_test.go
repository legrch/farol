package filesystem

import (
	"context"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// A volume that hangs says nothing and holds nobody.
func TestALookThatDoesNotEndSaysNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		end := make(chan struct{})
		files := Codex{resolve: func(string) (string, error) { <-end; return "/c", syscall.ENOENT }}
		ctx, done := context.WithTimeout(t.Context(), time.Second)
		defer done()
		if files.Missing(ctx, "/c") || files.Canonical(ctx, "/c") != "" {
			t.Error("said something")
		}
		close(end)
	})
}
