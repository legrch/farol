//go:build darwin || linux

package session

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

func leaseFile(t *testing.T, s *Repo) string {
	t.Helper()
	path, err := s.layout.Lease(document.BindingKey(binding))
	check(t, err)
	return path
}

func granted(t *testing.T, s *Repo) session.Grant {
	t.Helper()
	got, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	check(t, err)
	if got.Grant == nil {
		t.Fatalf("not admitted: %+v", got)
	}
	return *got.Grant
}

func TestReclaimsALeaseOnlyOfAProcessProvenDead(t *testing.T) {
	dir := root(t)
	first := granted(t, as(opened(t, dir), 4101, 'a', true))
	recovering := as(opened(t, dir), 4102, 'b', false)
	second := granted(t, recovering)
	if second.Token == first.Token {
		t.Error("the same token")
	}
	check(t, recovering.ReleaseGrant(ctx, second))
}

func TestDistinguishesAReusedProcessNumber(t *testing.T) {
	dir := root(t)
	granted(t, as(opened(t, dir), 4242, 'a', true))
	restarted := as(opened(t, dir), 4242, 'b', true)
	check(t, restarted.ReleaseGrant(ctx, granted(t, restarted)))
}

func TestFailsClosedWhileAForeignProcessIsAlive(t *testing.T) {
	dir := root(t)
	granted(t, as(opened(t, dir), 4242, 'a', true))
	held := files(t, dir)
	_, err := as(opened(t, dir), 4343, 'b', true).AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	refusal(t, err, "CONTEXT_ADMISSION_OWNER_AMBIGUOUS")
	for path, text := range files(t, dir) {
		if held[path] != text {
			t.Errorf("%s changed", path)
		}
	}
}

func TestADelayedReclaimerDoesNotRemoveALiveSuccessor(t *testing.T) {
	dir := root(t)
	granted(t, as(opened(t, dir), 4101, 'a', true))
	delayed := as(opened(t, dir), 4102, 'b', false)
	successor := as(opened(t, dir), 4103, 'c', false)
	successor.patience = 50 * time.Millisecond
	delayed.staleRead = func() {
		delayed.staleRead = nil
		// Past the owner lock, which another process does not share.
		grant, err := successor.acquire(ctx, binding)
		check(t, err)
		if grant != nil {
			t.Errorf("overtook the reclaimer: %+v", grant)
		}
	}
	current := granted(t, delayed)
	successor.alive = func(int64) bool { return true }
	_, err := successor.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	refusal(t, err, "CONTEXT_ADMISSION_OWNER_AMBIGUOUS")
	check(t, delayed.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  requestedSession(t, session.New(binding), asked),
		Grant: &current,
	}))
	check(t, delayed.ReleaseGrant(ctx, current))
}

func TestGivesUpOnALeaseThatKeepsChanging(t *testing.T) {
	dir := root(t)
	granted(t, as(opened(t, dir), 4101, 'a', true))
	s := as(opened(t, dir), 4102, 'b', false)
	other := byte('0')
	s.staleRead = func() {
		other++
		data, err := document.EncodeLease(document.Lease{
			ProcessID:         4101,
			ProcessInstanceID: s.instance,
			Token:             string(make32(other)),
		})
		check(t, err)
		put(t, leaseFile(t, s), string(data), 0o600)
	}
	_, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	refusal(t, err, "CONTEXT_ADMISSION_CONTENTION")
}

func make32(b byte) []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = b
	}
	return out
}

// The lease has its name only when its bytes are durable.
func TestACreateOnlyRecordIsNotSeenBeforeItIsDurable(t *testing.T) {
	s := opened(t, root(t))
	seen := 0
	s.disk = disk.Over(func(step string, do func() error) error {
		if step == "write" || step == "sync" {
			if _, err := os.Lstat(leaseFile(t, s)); seen == 0 && err == nil {
				t.Error("named before durable")
			}
		}
		if step == "publish" {
			seen++
		}
		return do()
	})
	check(t, s.ReleaseGrant(ctx, granted(t, s)))
}

// A writer that ended between naming a record and removing its temporary left
// a lease and admissions that are complete.
func TestRecoversWhatATerminatedWriterNamed(t *testing.T) {
	dir := root(t)
	dead := as(opened(t, dir), 4101, 'a', true)
	granted(t, dead)
	for i, path := range []string{leaseFile(t, dead), dead.layout.Epochs(binding) + "/1.json"} {
		check(t, os.Link(path, path[:len(path)-len(filepathBase(path))]+"."+filepathBase(path)+".tmp-000000000000000"+string(rune('0'+i))))
	}
	next := as(opened(t, dir), 4102, 'b', false)
	check(t, next.ReleaseGrant(ctx, granted(t, next)))
}

func filepathBase(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[i+1:]
		}
	}
	return path
}

func TestALeaseThatCannotBeReadIsNotTakenOver(t *testing.T) {
	for text, code := range map[string]string{
		"{":                   "CONTEXT_LEASE_CORRUPT",
		`{"schemaVersion":2}`: "CONTEXT_LEASE_UNSUPPORTED",
		"":                    "CONTEXT_LEASE_UNSAFE",
	} {
		s := opened(t, root(t))
		check(t, s.directory(s.layout.Task(binding)))
		put(t, leaseFile(t, s), text, 0o600)
		_, err := s.AdmitAttempt(ctx, session.Admission{
			Binding:     binding,
			SourceEpoch: 1,
			Request:     asked,
		})
		refusal(t, err, code)
	}
}

const takeoverRoot = "FAROL_CONTEXT_TAKEOVER_ROOT"

// Reclaimer is not a test: the takeover test starts it. It stops after its
// last read of the stale lease until told to go on, and then holds what it got
// until told to end.
func TestReclaimer(t *testing.T) {
	dir := os.Getenv(takeoverRoot)
	if dir == "" {
		t.Skip("run by TestASlowReclaimerIsNotOvertaken")
	}
	told := bufio.NewReader(os.Stdin)
	wait := func() { _, err := told.ReadString('\n'); check(t, err) }
	s := opened(t, dir)
	s.reread = func() {
		s.reread = nil
		os.Stdout.WriteString("paused\n")
		wait()
	}
	got, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	check(t, err)
	if got.Grant == nil {
		t.Fatalf("%+v", got)
	}
	os.Stdout.WriteString("granted " + got.Grant.Token + "\n")
	wait()
}

// Another process must not take over a stale lease while one is about to remove
// it: the slow one would then remove the successor's.
func TestASlowReclaimerIsNotOvertaken(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	s.patience = 100 * time.Millisecond
	ended := exec.Command("true")
	check(t, ended.Run())
	check(t, s.directory(s.layout.Task(binding)))
	stale, err := document.EncodeLease(document.Lease{
		ProcessID:         int64(ended.Process.Pid),
		ProcessInstanceID: strings.Repeat("d", 32),
		Token:             strings.Repeat("e", 32),
	})
	check(t, err)
	put(t, leaseFile(t, s), string(stale), 0o600)

	child := exec.Command(os.Args[0], "-test.run=^TestReclaimer$", "-test.count=1")
	child.Env = append(os.Environ(), takeoverRoot+"="+dir)
	input, err := child.StdinPipe()
	check(t, err)
	output, err := child.StdoutPipe()
	check(t, err)
	check(t, child.Start())
	defer func() {
		input.Close()
		io.Copy(io.Discard, output)
		child.Wait()
	}()
	lines := bufio.NewReader(output)
	said := func(prefix string) string {
		t.Helper()
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				t.Fatalf("waiting for %q: %v", prefix, err)
			}
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
				return strings.TrimSpace(rest)
			}
		}
	}
	tell := func() { _, err := io.WriteString(input, "\n"); check(t, err) }

	said("paused")
	got, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	check(t, err)
	if got.Grant != nil || got.Conflict != "" {
		t.Errorf("took over beside the reclaimer: %+v", got)
	}
	tell()
	token := said("granted")
	_, err = s.AdmitAttempt(ctx, session.Admission{
		Binding:     binding,
		SourceEpoch: 1,
		Request:     asked,
	})
	refusal(t, err, "CONTEXT_ADMISSION_OWNER_AMBIGUOUS")
	lease, found, err := s.held(binding)
	check(t, err)
	if !found || lease.Token != token {
		t.Errorf("the reclaimer's lease is gone: %v %+v", found, lease)
	}
	tell()
}
