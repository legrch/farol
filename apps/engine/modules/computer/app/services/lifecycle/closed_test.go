//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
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
			entered := false
			held, err := HoldClosed(ctx, markers, func(claim *lifecyclerepo.Claim, current func() error) (capability.ExecutionDrain, error) {
				entered = true
				if err := claim.Check(); err != nil {
					return nil, err
				}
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

// steps is a lifetime whose every step is recorded and can fail.
type steps struct {
	*faults
	calls []string
	fail  string
	// checks counts the lifetime's own checks; failCheck names the one that fails.
	checks, failCheck int
}

func (s *steps) step(name string) error {
	s.calls = append(s.calls, name)
	if s.fail == name {
		return errDisk
	}
	return nil
}

type stepClaim struct{ s *steps }

func (c stepClaim) Release() error { return c.s.step("release lifetime") }
func (c stepClaim) Check() error {
	if c.s.checks++; c.s.checks == c.s.failCheck {
		return errDisk
	}
	return nil
}

type stepDrain struct{ s *steps }

func (d stepDrain) Check(context.Context) error { return d.s.step("check drain") }
func (d stepDrain) Close() error                { return d.s.step("close drain") }

func (s *steps) ClaimClosed(context.Context) (stepClaim, error) {
	return stepClaim{s}, s.step("claim")
}

// The claim comes first and goes last. Whatever step fails, all that was taken is
// given up once, in reverse, and nothing that was not taken is touched.
func TestHoldClosedGivesUpInReverseWhateverStepFails(t *testing.T) {
	undone := []string{"close drain", "release lifetime"}
	for name, test := range map[string]struct {
		fail      string
		failCheck int
		none      bool
		want      []string
	}{
		"claim":                   {fail: "claim", want: []string{"claim"}},
		"first check":             {failCheck: 1, want: []string{"claim", "release lifetime"}},
		"check before the drain":  {failCheck: 2, want: []string{"claim", "release lifetime"}},
		"drain":                   {fail: "take", want: []string{"claim", "take", "release lifetime"}},
		"no drain":                {none: true, want: []string{"claim", "take", "release lifetime"}},
		"check after the drain":   {failCheck: 3, want: append([]string{"claim", "take"}, undone...)},
		"the drain's own check":   {fail: "check drain", want: append([]string{"claim", "take", "check drain"}, undone...)},
		"last check of admission": {failCheck: 6, want: append([]string{"claim", "take", "check drain"}, undone...)},
	} {
		t.Run(name, func(t *testing.T) {
			s, markers, _ := fixture(t)
			stop(t, s)
			files := &steps{faults: markers, fail: test.fail, failCheck: test.failCheck}
			held, err := HoldClosed(ctx, files, func(claim stepClaim, _ func() error) (capability.ExecutionDrain, error) {
				if claim.s != files {
					t.Error("another claim lent")
				}
				if err := files.step("take"); err != nil || test.none {
					return nil, err
				}
				return stepDrain{files}, nil
			})
			if held != nil || err == nil || !test.none && !errors.Is(err, errDisk) {
				t.Fatal("admitted", held, err)
			}
			if !slices.Equal(files.calls, test.want) {
				t.Fatal(files.calls)
			}
		})
	}
	t.Run("end", func(t *testing.T) {
		for _, fail := range []string{"", "close drain", "release lifetime"} {
			s, markers, _ := fixture(t)
			stop(t, s)
			files := &steps{faults: markers, fail: fail}
			held, err := HoldClosed(ctx, files, func(stepClaim, func() error) (capability.ExecutionDrain, error) { return stepDrain{files}, nil })
			if err != nil {
				t.Fatal(err)
			}
			if err := held.Close(); (err == nil) != (fail == "") {
				t.Fatal(fail, err)
			}
			if !slices.Equal(files.calls, append([]string{"claim", "check drain", "check drain"}, undone...)) {
				t.Fatal(files.calls)
			}
		}
	})
	if held, err := HoldClosed[stepClaim](ctx, nil, nil); held != nil || !errors.Is(err, domain.ErrMember) {
		t.Fatal("held without files", err)
	}
	files := &steps{}
	if held, err := HoldClosed(ctx, files, nil); held != nil || !errors.Is(err, domain.ErrMember) || len(files.calls) != 0 {
		t.Fatal("claimed without a drain to take", err)
	}
}
