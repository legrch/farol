//go:build darwin || linux

package lifecycle

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	fence "github.com/legrch/farol/modules/computer/app/services/fence"
	fences "github.com/legrch/farol/modules/computer/domain/fence"
	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
	files "github.com/legrch/farol/modules/computer/infra/repos/fence"
	markers "github.com/legrch/farol/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// TestMain also runs the test binary as a Computer MCP process: it joins the
// prepared contract and lives until it is killed. It keeps no reference to its
// membership and collects garbage, as a caller that dropped it would.
func TestMain(m *testing.M) {
	root := os.Getenv("LIFETIME_MEMBER_ROOT")
	if root == "" {
		os.Exit(m.Run())
	}
	if code := serve(root, os.Getenv("LIFETIME_MEMBER_LEAVE") != ""); code != 0 {
		os.Exit(code)
	}
	collect()
	_, _ = os.Stdout.WriteString("joined\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// serve joins, and may fail to leave. It returns nothing that holds the member.
func serve(root string, leave bool) int {
	history, err := files.New(root)
	if err != nil {
		return 2
	}
	repo, err := markers.New(root)
	if err != nil {
		return 2
	}
	faulty := &faults{Repo: repo}
	s, err := New(faulty, fence.Borrow(fence.New(history, time.Now)))
	if err != nil {
		return 3
	}
	joined, err := s.Join(ctx, JoinCommand{Digest: a})
	if err != nil {
		return 4
	}
	if leave {
		faulty.unmark = errDisk
		if _, err := s.Leave(ctx, LeaveCommand{Member: joined.Member}); err == nil {
			return 5
		}
	}
	return 0
}

// collect runs the collector and lets what it queued run.
func collect() {
	for range 2 {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
	}
}

// process starts another member of the root and returns how to kill it.
func process(t *testing.T, root string, environment ...string) (kill func()) {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(append(os.Environ(), "LIFETIME_MEMBER_ROOT="+root), environment...)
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
	kill = sync.OnceFunc(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
		_ = input.Close()
	})
	t.Cleanup(kill)
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "joined\n" {
		t.Fatal(line, err)
	}
	return kill
}

// The lifetime is the process's: nothing the program drops may give it up.
func TestADroppedMemberKeepsTheLifetimeUntilItsProcessEnds(t *testing.T) {
	for name, environment := range map[string][]string{
		"dropped":              nil,
		"after a failed leave": {"LIFETIME_MEMBER_LEAVE=fail"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, root := fixture(t)
			if err := prepare(s, a); err != nil {
				t.Fatal(err)
			}
			kill := process(t, root, environment...)
			stop(t, s)
			if _, err := s.Wait(ctx, WaitCommand{Patience: time.Millisecond}); !errors.Is(err, domain.ErrMember) {
				t.Fatal("a living process lost its lifetime", err)
			}
			kill()
			if _, err := s.Wait(ctx, WaitCommand{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAStopIsProvenOnlyOnceTheOtherProcessIsGone(t *testing.T) {
	s, repo, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	kill := process(t, root)
	stop(t, s)
	short := time.Millisecond
	if _, err := s.Wait(ctx, WaitCommand{Patience: short}); !errors.Is(err, domain.ErrMember) {
		t.Fatal(err)
	}
	if err := confirm(s, short); !errors.Is(err, domain.ErrMember) {
		t.Fatal("confirmed beside a living member", err)
	}
	if proof, err := s.Proof(ctx, ProofQuery{}); err != nil || proof.Proof != nil {
		t.Fatal(proof, err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
	kill()
	if _, err := s.Wait(ctx, WaitCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
	proof, err := s.Proof(ctx, ProofQuery{})
	if err != nil || proof.Proof == nil || proof.Proof.Lifetime == "" || proof.Proof.Stop != 1 || proof.Proof.Preparation != 1 {
		t.Fatal(proof, err)
	}
	entries, err := repo.Entries()
	if err != nil || !strings.Contains(strings.Join(entries, " "), "active-") {
		t.Fatal("the dead member's history is gone", entries, err)
	}
	// Another owner reads the same markers and knows of no proof.
	other, _, _ := at(t, root)
	if got := observe(t, other); !got.Stopping || !got.Unconfirmed {
		t.Fatal(got)
	}
}

func TestANewerStopDuringAProofLeavesItUnconfirmed(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.releasing = func(string) { stop(t, s) }
	if err := confirm(s, 0); !errors.Is(err, domain.ErrStop) {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}

func TestAProofThatCannotGiveTheLockUpConfirmsNothing(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.release = errDisk
	if err := confirm(s, 0); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}

// What was asked before a Stop, or of another owner, neither reopens admission
// nor confirms it, and writes nothing.
func TestAnOlderRevisionIsRefusedAndWritesNothing(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	before := current(s)
	stop(t, s)
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
	for _, seen := range []Revision{before, {Lifetime: "other", Stop: current(s).Stop}, {}} {
		_, err := s.Prepare(ctx, PrepareCommand{Digest: b, Seen: seen})
		if !errors.Is(err, domain.ErrStopped) || failure.Of(err) != failure.Refused {
			t.Fatal(seen, err)
		}
		if _, err := s.Confirm(ctx, ConfirmCommand{Seen: seen}); !errors.Is(err, domain.ErrStop) {
			t.Fatal(seen, err)
		}
	}
	if there, err := repo.Marker(domain.Prepared(b)); there || err != nil {
		t.Fatal("something was written", err)
	}
	if proof, err := s.Proof(ctx, ProofQuery{}); err != nil || proof.Proof == nil || proof.Revision == before {
		t.Fatal("an overtaken call forgot the confirmation", proof, err)
	}
}

// A Stop that arrives during the wait for the lock, or during the checks under
// it, is found before anything is written.
func TestAStopBeforeTheFirstWriteLeavesNothingWritten(t *testing.T) {
	for name, when := range map[string]func(*faults, func()){
		"during the wait":   func(f *faults, stop func()) { f.locking = stop },
		"during the checks": func(f *faults, stop func()) { f.fenced = stop },
	} {
		t.Run(name, func(t *testing.T) {
			s, repo, _ := fixture(t)
			if err := prepare(s, a); err != nil {
				t.Fatal(err)
			}
			when(repo, func() { stop(t, s) })
			err := prepare(s, b)
			if !errors.Is(err, domain.ErrStopped) || failure.Of(err) != failure.Refused {
				t.Fatal(err)
			}
			for _, marker := range []string{domain.Prepared(b), domain.Revoked(a)} {
				if there, err := repo.Marker(marker); there || err != nil {
					t.Fatal("something was written", marker, err)
				}
			}
		})
	}
	s, repo, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	stop(t, s)
	asked := current(s)
	repo.locking = func() { stop(t, s) }
	if _, err := s.Confirm(ctx, ConfirmCommand{Seen: asked}); !errors.Is(err, domain.ErrStop) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	if there, err := repo.Marker(domain.Revoked(a)); there || err != nil {
		t.Fatal("an overtaken confirmation revoked", err)
	}
}

// Once the new owner is admitted something has started: history that cannot be
// preserved then leaves the start unknown, never refused.
func TestAFreshStartWhoseHistoryFailsAfterTheAdmissionIsUnknown(t *testing.T) {
	s, _, root := fixture(t)
	directory := filepath.Join(root, "execution-fence")
	admit := func(context.Context) error {
		return errors.Join(os.Mkdir(directory, 0o700), os.WriteFile(filepath.Join(directory, "shell-old"), nil, 0o600))
	}
	_, err := s.Fresh(ctx, FreshCommand{Admit: admit})
	if !errors.Is(err, fences.ErrShell) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

func TestFreshHoldsTheLifetimeThroughTheAdmission(t *testing.T) {
	s, repo, root := fixture(t)
	stop(t, s)
	other, _, _ := at(t, root)
	admit := func(inner error) FreshCommand {
		return FreshCommand{Admit: func(ctx2 context.Context) error {
			if _, err := repo.Repo.Lock(ctx2, false, 0); !errors.Is(err, domain.ErrMember) {
				t.Fatal("a member could join during the admission", err)
			}
			return inner
		}}
	}
	if _, err := other.Fresh(ctx, admit(errDisk)); !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
	if got := observe(t, other); !got.Unconfirmed {
		t.Fatal("a failed start passed the stop", got)
	}
	result, err := other.Fresh(ctx, admit(nil))
	if err != nil || result.Interrupted {
		t.Fatal(result, err)
	}
	if got := observe(t, other); !got.Stopping || got.Unconfirmed {
		t.Fatal(got)
	}
	if proof, err := other.Proof(ctx, ProofQuery{}); err != nil || proof.Proof != nil {
		t.Fatal("a fresh start acknowledged a stop", proof, err)
	}
}

// A preparation that was counted before a confirmation and publishes after it
// reopens the admission that confirmation spoke of.
func TestAPreparationThatPublishesAfterAConfirmationLeavesNoProof(t *testing.T) {
	for name, between := range map[string]bool{
		"after the confirmation":           false,
		"between the proof and its record": true,
	} {
		t.Run(name, func(t *testing.T) {
			s, repo, _ := fixture(t)
			stop(t, s)
			paused, resume, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			repo.locking = func() { close(paused); <-resume }
			go func() { done <- prepare(s, a) }()
			<-paused
			finish := func() {
				close(resume)
				if err := <-done; err != nil {
					t.Error(err)
				}
			}
			if between {
				repo.unlocked = finish
			}
			err := confirm(s, 0)
			if between && !errors.Is(err, domain.ErrStop) || !between && err != nil {
				t.Fatal(err)
			}
			if !between {
				finish()
			}
			if proof, err := s.Proof(ctx, ProofQuery{}); err != nil || proof.Proof != nil {
				t.Fatal("a proof beside a reopened admission", proof, err)
			}
		})
	}
}

// A waiting read answers a Stop of its owner at once, a Stop written by another
// owner of the root soon after, and says after its patience that there is none.
func TestAStopRaisesWhatAReaderHolds(t *testing.T) {
	s, _, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	observe := func() *ObserveResult {
		now, err := s.Observe(ctx, ObserveQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return now
	}
	before := observe()
	select {
	case <-before.Raised:
		t.Fatal("a Stop nobody asked for")
	default:
	}
	stop(t, s)
	select {
	case <-before.Raised:
	default:
		t.Fatal("the Stop raised nothing")
	}
	if !observe().Stopping {
		t.Fatal("a standing Stop is not seen")
	}
}

// The original Stop of an earlier run is released only where no shell command is
// unproven, neither as a marker nor as the history a start made of one. A held
// one keeps its marker, where it fences every tool.
func TestAFreshStartAsksForTheInheritedStopBeforeItArchives(t *testing.T) {
	_, _, root := fixture(t)
	shells := filepath.Join(root, fences.Directory)
	if err := errors.Join(os.Mkdir(shells, 0o700), os.WriteFile(filepath.Join(shells, fences.Shell("left")), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	var asked []bool
	pending := true
	start := func(t *testing.T) *FreshResult {
		t.Helper()
		s, _, _ := at(t, root)
		result, err := s.Fresh(ctx, FreshCommand{
			Admit: func(context.Context) error { return nil },
			Inherited: func(_ context.Context, proven bool) (bool, error) {
				asked = append(asked, proven)
				return pending && !proven, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	marked := func(t *testing.T) bool {
		t.Helper()
		_, repo, _ := at(t, root)
		fenced, err := repo.Fenced()
		if err != nil {
			t.Fatal(err)
		}
		return errors.Is(domain.Clean(fenced), domain.ErrShell)
	}
	for range 2 {
		if result := start(t); !result.Interrupted || !marked(t) {
			t.Fatal("a held stop let its marker become history", result)
		}
	}
	// Without a Stop that waits for it the marker is history as before.
	pending = false
	if result := start(t); !result.Interrupted || marked(t) {
		t.Fatal(result)
	}
	// The history of it still counts for a Stop that a later death leaves.
	start(t)
	if !slices.Equal(asked, []bool{false, false, false, false}) {
		t.Fatal(asked)
	}
}

// What the owner of the stop cannot answer leaves the start unknown: the core
// has started by then.
func TestAFreshStartWhoseInheritedStopCannotBeAskedIsUnknown(t *testing.T) {
	s, _, _ := fixture(t)
	_, err := s.Fresh(ctx, FreshCommand{
		Admit:     func(context.Context) error { return nil },
		Inherited: func(context.Context, bool) (bool, error) { return false, errDisk },
	})
	if !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

// The mark that holds the resume outlives its owner and every halt, preparation
// and fresh start, is made once, and goes only when it is released.
func TestTheHeldResumeStandsUntilItIsReleased(t *testing.T) {
	s, _, root := fixture(t)
	held := func(s *Service) bool {
		t.Helper()
		out, err := s.ResumeHeld(ctx, ResumeHeldQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return out.Held
	}
	release := func(s *Service) {
		t.Helper()
		if _, err := s.ReleaseResume(ctx, ReleaseResumeCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	if held(s) {
		t.Fatal("marked before anyone asked")
	}
	release(s)
	for _, made := range []bool{true, false} {
		out, err := s.HoldResume(ctx, HoldResumeCommand{})
		if err != nil || out.Made != made {
			t.Fatal("made the mark:", made, out, err)
		}
	}
	stop(t, s)
	next, _, _ := at(t, root)
	if _, err := next.Fresh(ctx, FreshCommand{Admit: func(context.Context) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if err := prepare(next, a); err != nil {
		t.Fatal(err)
	}
	if !held(next) {
		t.Fatal("the mark was lost")
	}
	release(next)
	if held(next) || held(s) {
		t.Fatal("the mark stayed")
	}
	// What cannot be read holds, and is removed as a whole one is.
	mark := filepath.Join(root, domain.Directory, domain.ResumeHeld)
	if err := os.WriteFile(mark, []byte("foreign\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResumeHeld(ctx, ResumeHeldQuery{}); err == nil {
		t.Fatal("a foreign mark was read")
	}
	release(s)
	if held(s) {
		t.Fatal("a foreign mark stayed")
	}
}
