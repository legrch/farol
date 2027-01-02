//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestClearAnswers(t *testing.T) {
	ctx := context.Background()
	record := made(t, "https://chatgpt.com/c/12345678")
	real := native()
	stopped, stop := context.WithCancel(ctx)
	stop()
	for _, tc := range []struct {
		name   string
		answer string
		kept   bool
		ctx    context.Context
		inject func(r *Repo)
	}{
		{"cancelled", "refused", true, stopped, func(*Repo) {}},
		{"unlink that did nothing", "refused", true, ctx, func(r *Repo) {
			r.system.unlinkat = func(int, string, int) error { return errInjected }
		}},
		{"unlink that reports a failure after the removal", "unproven", false, ctx, func(r *Repo) {
			r.system.unlinkat = func(directory int, name string, flags int) error {
				return errors.Join(real.unlinkat(directory, name, flags), errInjected)
			}
		}},
		{"directory sync", "unproven", false, ctx, func(r *Repo) {
			r.system.sync = func(*os.File) error { return errInjected }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := opened(t)
			if r.SaveConversation(ctx, record) != "written" {
				t.Fatal("no record")
			}
			tc.inject(r)
			if answer := r.DeleteConversation(tc.ctx); string(answer) != tc.answer {
				t.Fatal(answer)
			}
			if (content(t, r) != "") != tc.kept {
				t.Fatal("kept:", !tc.kept)
			}
		})
	}
}

// Finding nothing is a proof only once the directory is durable: an earlier
// clear may have removed the record and failed to sync.
func TestClearOfNothingStillSyncs(t *testing.T) {
	r := opened(t)
	r.system.sync = func(*os.File) error { return errInjected }
	if answer := r.DeleteConversation(context.Background()); answer != "unproven" {
		t.Fatal(answer)
	}
}

// A record that became another entry while the removal failed proves nothing,
// and that entry stays.
func TestClearLeavesAForeignEntry(t *testing.T) {
	ctx := context.Background()
	r := opened(t)
	if r.SaveConversation(ctx, made(t, "https://chatgpt.com/c/12345678")) != "written" {
		t.Fatal("no record")
	}
	r.system.unlinkat = func(_ int, entry string, _ int) error {
		foreign(t, r, entry)
		return errInjected
	}
	if answer := r.DeleteConversation(ctx); answer != "unproven" {
		t.Fatal(answer)
	}
	if content(t, r) != "not ours" {
		t.Fatal(content(t, r))
	}
}
