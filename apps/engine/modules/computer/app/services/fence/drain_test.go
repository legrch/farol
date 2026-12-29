//go:build darwin || linux

package fence

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// A core that dies holding a drain or a raise leaves its mutation directory:
// effects run again, nothing is raised or drained until a fresh start.
func TestWhatTheNextStartFindsAfterAHolderDied(t *testing.T) {
	for _, role := range []string{"drain", "raise"} {
		t.Run(role, func(t *testing.T) {
			s, _, root := fixture(t)
			s.patience = 0
			child := exec.Command(os.Args[0], "-test.run=^$")
			child.Env = append(os.Environ(), "FENCE_SHELL_ROOT="+root, "FENCE_HOLDER_ROLE="+role)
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
			t.Cleanup(func() {
				_ = child.Process.Kill()
				_ = child.Wait()
				_ = input.Close()
			})
			if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "held\n" {
				t.Fatal(line, err)
			}
			if err := admitted(t, s); !errors.Is(err, domain.ErrActive) {
				t.Fatal("an effect ran beside the holder", err)
			}
			if err := child.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = child.Wait()
			if err := admitted(t, s); err != nil {
				t.Fatal(err)
			}
			if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrHeld) {
				t.Fatal(err)
			}
			if _, err := s.Drain(ctx, DrainCommand{}); !errors.Is(err, domain.ErrHeld) {
				t.Fatal(err)
			}
			if _, err := s.Archive(ctx, ArchiveCommand{}); err != nil {
				t.Fatal(err)
			}
			if err := raise(s, "1", "t"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
