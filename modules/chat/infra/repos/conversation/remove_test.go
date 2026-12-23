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
		name, answer string
		kept         bool
		ctx          context.Context
		inject       func(r *Repository)
	}{
		{"cancelled", "refused", true, stopped, func(*Repository) {}},
		{"unlink that did nothing", "refused", true, ctx, func(r *Repository) {
			r.system.unlinkat = func(int, string, int) error { return errInjected }
		}},
		{"unlink that reports a failure after the removal", "unproven", false, ctx, func(r *Repository) {
			r.system.unlinkat = func(directory int, name string, flags int) error {
				return errors.Join(real.unlinkat(directory, name, flags), errInjected)
			}
		}},
		{"directory sync", "unproven", false, ctx, func(r *Repository) {
			r.system.sync = func(*os.File) error { return errInjected }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := opened(t)
			if r.Save(ctx, record) != "written" {
				t.Fatal("no record")
			}
			tc.inject(r)
			if answer := r.Clear(tc.ctx); string(answer) != tc.answer {
				t.Fatal(answer)
			}
			if (content(t, r) != "") != tc.kept {
				t.Fatal("kept:", !tc.kept)
			}
		})
	}
}
