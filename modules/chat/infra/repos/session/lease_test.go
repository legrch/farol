//go:build darwin || linux

package session

import (
	"os"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/session"
)

func leaseFile(t *testing.T, s *Store) string {
	t.Helper()
	path, err := s.layout.Lease(BindingKey(binding))
	check(t, err)
	return path
}

func granted(t *testing.T, s *Store) session.Grant {
	t.Helper()
	got, err := s.Admit(ctx, binding, 1, asked)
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
	check(t, recovering.Release(ctx, second))
}

func TestDistinguishesAReusedProcessNumber(t *testing.T) {
	dir := root(t)
	granted(t, as(opened(t, dir), 4242, 'a', true))
	restarted := as(opened(t, dir), 4242, 'b', true)
	check(t, restarted.Release(ctx, granted(t, restarted)))
}

func TestFailsClosedWhileAForeignProcessIsAlive(t *testing.T) {
	dir := root(t)
	granted(t, as(opened(t, dir), 4242, 'a', true))
	held := files(t, dir)
	_, err := as(opened(t, dir), 4343, 'b', true).Admit(ctx, binding, 1, asked)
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
	var current session.Grant
	delayed.staleRead = func() {
		if delayed.staleRead = nil; current.Token == "" {
			current = granted(t, successor)
			delayed.alive = func(int64) bool { return true }
		}
	}
	_, err := delayed.Admit(ctx, binding, 1, asked)
	refusal(t, err, "CONTEXT_ADMISSION_OWNER_AMBIGUOUS")
	check(t, successor.Save(ctx, requestedSession(t, session.New(binding), asked), &current))
	check(t, successor.Release(ctx, current))
}

func TestGivesUpOnALeaseThatKeepsChanging(t *testing.T) {
	dir := root(t)
	granted(t, as(opened(t, dir), 4101, 'a', true))
	s := as(opened(t, dir), 4102, 'b', false)
	other := byte('0')
	s.staleRead = func() {
		other++
		data, err := EncodeLease(Lease{4101, s.instance, string(make32(other))})
		check(t, err)
		put(t, leaseFile(t, s), string(data), 0o600)
	}
	_, err := s.Admit(ctx, binding, 1, asked)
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
	s.disk.around = func(step string, do func() error) error {
		if step == "write" || step == "sync" {
			if _, err := os.Lstat(leaseFile(t, s)); seen == 0 && err == nil {
				t.Error("named before durable")
			}
		}
		if step == "publish" {
			seen++
		}
		return do()
	}
	check(t, s.Release(ctx, granted(t, s)))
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
	check(t, next.Release(ctx, granted(t, next)))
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
		"{": "CONTEXT_LEASE_CORRUPT", `{"schemaVersion":2}`: "CONTEXT_LEASE_UNSUPPORTED", "": "CONTEXT_LEASE_UNSAFE",
	} {
		s := opened(t, root(t))
		check(t, s.directory(s.layout.Task(binding)))
		put(t, leaseFile(t, s), text, 0o600)
		_, err := s.Admit(ctx, binding, 1, asked)
		refusal(t, err, code)
	}
}
