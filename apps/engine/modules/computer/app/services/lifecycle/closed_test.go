//go:build darwin || linux

package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
)

func TestClosedUpdateHoldsTheMembersThroughDrain(t *testing.T) {
	for _, mode := range []string{"normal", "no stop", "busy", "outstanding", "changed", "retired", "stop lost on exit", "maintenance on exit"} {
		t.Run(mode, func(t *testing.T) {
			s, markers, root := fixture(t)
			member, err := markers.Lock(ctx, false, 0)
			if err != nil {
				t.Fatal(err)
			}
			if mode != "no stop" {
				stop(t, s)
			}
			if mode == "busy" {
				if _, err := markers.ClaimClosed(ctx); err == nil {
					t.Fatal("claimed over living member")
				}
				if err := member.Release(); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err := member.Release(); err != nil {
				t.Fatal(err)
			}
			if mode == "outstanding" {
				if _, err := markers.Mark("reconciling-prior"); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "retired" {
				path := filepath.Join(root, "mutations")
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "unresolved"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			claim, err := markers.ClaimClosed(ctx)
			if err != nil {
				t.Fatal(err)
			}
			entered := false
			held, err := HoldClosed(ctx, markers, claim, func(current func() error) (capability.ExecutionDrain, error) {
				entered = true
				repo, err := files.ForDrain(root, current)
				if err != nil {
					return nil, err
				}
				return fence.DrainClosed(ctx, repo, mutation.Retired{Root: root}, time.Now)
			})
			want := mode == "normal" || mode == "changed" || mode == "stop lost on exit" || mode == "maintenance on exit"
			if (err == nil) != want || entered != (want || mode == "retired") {
				t.Fatal("wrong admission", err, entered)
			}
			if want {
				if _, err := markers.Lock(ctx, false, 0); !errors.Is(err, domain.ErrMember) {
					t.Fatal("live member admitted", err)
				}
				if mode == "changed" {
					if err := markers.Resume(); err != nil {
						t.Fatal(err)
					}
				}
				if err := held.Check(ctx); (err == nil) != (mode != "changed") {
					t.Fatal("changed Stop", err)
				}
				switch mode {
				case "stop lost on exit":
					if err := markers.Resume(); err != nil {
						t.Fatal(err)
					}
				case "maintenance on exit":
					if _, err := markers.Mark("reconciling-prior"); err != nil {
						t.Fatal(err)
					}
				}
				if err := held.Close(); (err == nil) != (mode == "normal") {
					t.Fatal(err)
				}
				if held.Check(ctx) == nil {
					t.Fatal("admitted after close")
				}
			}
			next, err := markers.Lock(ctx, false, 0)
			if err != nil {
				t.Fatal("leaked lifetime", err)
			}
			if err := next.Release(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
