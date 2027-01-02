//go:build darwin || linux

package fence

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
)

// TestMain also runs the test binary as the second process of a lock test: it
// takes the named exclusion under the root it was given and holds it until it
// is killed or its input ends.
func TestMain(m *testing.M) {
	how := os.Getenv("FENCE_HOLD")
	if how == "" {
		os.Exit(m.Run())
	}
	repo, err := New(os.Getenv("FENCE_ROOT"))
	if err != nil {
		os.Exit(2)
	}
	if how == "mutation" {
		_, err = repo.LockMutation(context.Background(), 0)
	} else {
		admission, failure := repo.LockAdmission(context.Background(), how == "exclusive")
		err = failure
		if admission != nil && admission.Busy {
			os.Exit(3)
		}
	}
	if err != nil {
		os.Exit(4)
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// hold starts another process that holds an exclusion, and answers how to kill
// it.
func hold(t *testing.T, repo *Repo, how string) func() {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(), "FENCE_HOLD="+how, "FENCE_ROOT="+repo.root)
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	kill := func() {
		if !killed {
			killed = true
			_ = child.Process.Kill()
			_ = child.Wait()
			_ = input.Close()
		}
	}
	t.Cleanup(kill)
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatal(line, err)
	}
	return kill
}

func TestAdmissionExcludesAcrossProcessesUntilTheHolderDies(t *testing.T) {
	ctx := context.Background()
	for _, held := range []struct {
		how      string
		shared   bool
		excluded bool
	}{{"shared", true, false}, {"exclusive", false, false}} {
		repo := fixture(t)
		kill := hold(t, repo, held.how)
		shared, err := repo.LockAdmission(ctx, false)
		if err != nil || shared.Busy == held.shared {
			t.Fatal(held.how, "shared", shared, err)
		}
		if !shared.Busy {
			if err := errors.Join(shared.Lock.Release(), shared.Lock.Release()); err != nil {
				t.Fatal(err)
			}
		}
		if admission, err := repo.LockAdmission(ctx, true); err != nil || !admission.Busy || admission.Lock != nil {
			t.Fatal(held.how, "exclusive", admission, err)
		}
		kill()
		admission, err := repo.LockAdmission(ctx, true)
		if err != nil || admission.Busy {
			t.Fatal(held.how, "after the death", admission, err)
		}
		if err := admission.Lock.Release(); err != nil {
			t.Fatal(err)
		}
	}
}
