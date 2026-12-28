package selftest

import (
	"context"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// processDouble is a check process whose reads return running reads first,
// then final. It records each call.
type processDouble struct {
	mu                     sync.Mutex
	startErr, readErr      error
	cancelErr              error
	running                int
	final                  *selftest.ShellRead
	cancelled              *selftest.ShellCancelled
	starts, reads, cancels int
	readAt                 []time.Duration
	began                  time.Time
	startHandle            string
	firstRead              *selftest.ShellRead
	afterRead              func()
}

func (p *processDouble) Start(context.Context) (*selftest.ShellStarted, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.starts++
	p.began = time.Now()
	if p.startErr != nil {
		return nil, p.startErr
	}
	handle := p.startHandle
	if handle == "" {
		handle = "handle"
	}
	return &selftest.ShellStarted{Handle: handle}, nil
}

func (p *processDouble) Read(context.Context) (*selftest.ShellRead, error) {
	p.mu.Lock()
	p.reads++
	p.readAt = append(p.readAt, time.Since(p.began))
	reads, after := p.reads, p.afterRead
	p.mu.Unlock()
	if after != nil {
		defer after()
	}
	if p.readErr != nil {
		return nil, p.readErr
	}
	if reads == 1 && p.firstRead != nil {
		return p.firstRead, nil
	}
	if reads <= p.running {
		return &selftest.ShellRead{Handle: "handle", State: selftest.ProcessRunning}, nil
	}
	return p.final, nil
}

func (p *processDouble) Cancel(context.Context) (*selftest.ShellCancelled, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancels++
	if p.cancelErr != nil {
		return nil, p.cancelErr
	}
	if p.cancelled != nil {
		return p.cancelled, nil
	}
	return &selftest.ShellCancelled{Status: selftest.CancelRequested}, nil
}

// confirmed is a confirmed terminal read with stdout, no stderr and exit 0.
func confirmed(stdout string) *selftest.ShellRead {
	zero := 0
	return &selftest.ShellRead{Handle: "handle", State: selftest.ProcessExited, RootState: selftest.RootExited, Supervisor: selftest.SupervisorExited, RootWaited: true, ExitCode: &zero,
		GroupCleanup: selftest.CleanupConfirmed, DescendantCleanup: selftest.CleanupConfirmed, OutputDrained: true,
		StdoutBase64: base64.StdEncoding.EncodeToString([]byte(stdout)), StdoutNext: uint64(len(stdout)), StdoutBytes: uint64(len(stdout))}
}

// cancelledRead is a confirmed terminal read of a cancelled process.
func cancelledRead() *selftest.ShellRead {
	out := confirmed("")
	out.ExitCode, out.CancelRequested, out.ExitSignal, out.State = nil, true, 15, selftest.ProcessTerminal
	return out
}

func (h *harness) check(ctx context.Context, p ShellProcess, kind ShellKind) CheckShellResult {
	out, err := h.v.CheckShell(ctx, CheckShellCommand{Process: p, Kind: kind, Operation: "check", CancelOperation: "check-cancel"})
	if err != nil || out == nil {
		panic("shell check refused")
	}
	return *out
}

func TestCheckShellPassesOnlyConfirmedOutput(t *testing.T) {
	h := newHarness(t, context.Background())
	for name, c := range map[string]struct {
		kind   ShellKind
		final  *selftest.ShellRead
		status string
		code   string
	}{
		"quick":          {ShellQuick, confirmed("farol self-test\n"), "pass", ""},
		"quick mismatch": {ShellQuick, confirmed("other\n"), "fail", "SELF_TEST_OUTPUT_MISMATCH"},
		"git":            {ShellGitVersion, confirmed("git version 2.45.0\n"), "pass", ""},
		"git mismatch":   {ShellGitVersion, confirmed("unexpected output\n"), "fail", "SELF_TEST_OUTPUT_MISMATCH"},
		"unconfirmed": {ShellQuick, func() *selftest.ShellRead {
			r := confirmed("farol self-test\n")
			r.GroupCleanup = selftest.CleanupPending
			return r
		}(), "unknown", "PROCESS_OUTCOME_UNKNOWN"},
		"undrained":      {ShellQuick, func() *selftest.ShellRead { r := confirmed("farol self-test\n"); r.OutputDrained = false; return r }(), "unknown", "PROCESS_OUTCOME_UNKNOWN"},
		"timed out":      {ShellQuick, func() *selftest.ShellRead { r := confirmed("farol self-test\n"); r.TimedOut = true; return r }(), "unknown", "PROCESS_OUTCOME_UNKNOWN"},
		"stderr":         {ShellQuick, func() *selftest.ShellRead { r := confirmed("farol self-test\n"); r.StderrBytes = 1; return r }(), "fail", "SELF_TEST_OUTPUT_MISMATCH"},
		"crossed handle": {ShellQuick, func() *selftest.ShellRead { r := confirmed("farol self-test\n"); r.Handle = "other"; return r }(), "unknown", "PROCESS_OUTCOME_UNKNOWN"},
		"unknown state":  {ShellQuick, &selftest.ShellRead{Handle: "handle", State: selftest.ProcessUnknown}, "unknown", "PROCESS_OUTCOME_UNKNOWN"},
		"missing read":   {ShellQuick, nil, "unknown", "PROCESS_OUTCOME_UNKNOWN"},
		"exit code":      {ShellQuick, func() *selftest.ShellRead { r := confirmed("farol self-test\n"); one := 1; r.ExitCode = &one; return r }(), "fail", "SELF_TEST_OUTPUT_MISMATCH"},
		"supervisor alive": {ShellQuick, func() *selftest.ShellRead {
			r := confirmed("farol self-test\n")
			r.Supervisor = selftest.SupervisorRunning
			return r
		}(), "unknown", "PROCESS_OUTCOME_UNKNOWN"},
	} {
		p := &processDouble{final: c.final}
		out := h.check(context.Background(), p, c.kind)
		if out.Status != c.status || out.Code != c.code || out.Operation != "check" || out.Handle != "handle" || p.starts != 1 || p.cancels != 0 {
			t.Fatal(name, out)
		}
		if c.final != nil && c.final.Handle == "handle" && c.final.State != selftest.ProcessUnknown && (out.Supervisor != c.final.Supervisor || out.DescendantCleanup != c.final.DescendantCleanup || out.GroupCleanup != c.final.GroupCleanup || out.RootWaited != c.final.RootWaited || out.OutputDrained != c.final.OutputDrained) {
			t.Fatal(name, "terminal facts not recorded", out)
		}
	}
}

func TestCheckShellCancelsOnlyARunningProcessOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	p := &processDouble{running: 1, final: cancelledRead()}
	if out := h.check(context.Background(), p, ShellCancel); out.Status != "pass" || out.CancelOperation != "check-cancel" || p.cancels != 1 || p.reads != 2 {
		t.Fatal("cancel check", out, p.reads)
	}
	p = &processDouble{running: 1, final: confirmed("")}
	if out := h.check(context.Background(), p, ShellCancel); out.Status != "fail" || out.Code != "SELF_TEST_CANCEL_NOT_CONFIRMED" {
		t.Fatal("unconfirmed cancellation passed", out)
	}
	p = &processDouble{final: cancelledRead()}
	if out := h.check(context.Background(), p, ShellCancel); out.Status != "fail" || out.Code != "SELF_TEST_PROCESS_NOT_RUNNING" || out.CancelOperation != "" || p.cancels != 0 {
		t.Fatal("ended process cancelled", out)
	}
	p = &processDouble{firstRead: &selftest.ShellRead{Handle: "handle", State: selftest.ProcessExited, RootState: selftest.RootRunning}}
	if out := h.check(context.Background(), p, ShellCancel); out.Status != "unknown" || out.Code != "PROCESS_OUTCOME_UNKNOWN" || p.cancels != 0 {
		t.Fatal("unconfirmed end before cancel", out)
	}
	p = &processDouble{running: 1, cancelled: &selftest.ShellCancelled{Status: selftest.CancelAlreadyTerminal}}
	if out := h.check(context.Background(), p, ShellCancel); out.Status != "unknown" || out.Code != "PROCESS_OUTCOME_UNKNOWN" || p.cancels != 1 || p.reads != 1 {
		t.Fatal("unrequested cancellation", out)
	}
	p = &processDouble{running: 1, cancelErr: &ShellFailure{Code: "PROCESS_CANCEL_LOST"}}
	if out := h.check(context.Background(), p, ShellCancel); out.Status != "unknown" || out.Code != "PROCESS_CANCEL_LOST" || p.cancels != 1 || p.reads != 1 {
		t.Fatal("lost cancellation", out)
	}
}

func TestCheckShellClassifiesPortFailures(t *testing.T) {
	h := newHarness(t, context.Background())
	refused := &ShellFailure{Code: "PROCESS_REFUSED", Refused: true}
	if out := h.check(context.Background(), &processDouble{startErr: refused}, ShellQuick); out.Status != "fail" || out.Code != "PROCESS_REFUSED" || out.Handle != "" {
		t.Fatal("refused start", out)
	}
	if out := h.check(context.Background(), &processDouble{startErr: &ShellFailure{Code: "PROCESS_LOST"}}, ShellQuick); out.Status != "unknown" || out.Code != "PROCESS_LOST" {
		t.Fatal("unknown start", out)
	}
	if out := h.check(context.Background(), &processDouble{startErr: errors.New("unclassified")}, ShellQuick); out.Status != "unknown" || out.Code != "PROCESS_OUTCOME_UNKNOWN" {
		t.Fatal("unclassified start", out)
	}
	if out := h.check(context.Background(), &processDouble{readErr: refused}, ShellQuick); out.Status != "unknown" || out.Code != "PROCESS_REFUSED" || out.Handle != "handle" {
		t.Fatal("a refusal after start settled the process", out)
	}
	out, err := h.v.CheckShell(context.Background(), CheckShellCommand{Kind: ShellQuick, Operation: "check"})
	if err != nil || out.Status != "unknown" || out.Operation != "check" {
		t.Fatal("check without a process", out, err)
	}
}

// A running process is read again exactly once per 25 ms: never before.
func TestCheckShellPollsEveryTwentyFiveMilliseconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		p := &processDouble{running: 3, final: confirmed("farol self-test\n")}
		out := h.check(context.Background(), p, ShellQuick)
		if out.Status != "pass" || p.reads != 4 {
			t.Fatal("poll", out, p.reads)
		}
		for i, at := range p.readAt {
			if at != time.Duration(i)*shellPoll {
				t.Fatal("read off the 25 ms pace", i, at, p.readAt)
			}
		}
		if shellPoll != 25*time.Millisecond {
			t.Fatal("poll interval", shellPoll)
		}
	})
}

// Ending the context while waiting is unknown, with no further read.
func TestCheckShellCancelledWhileWaitingIsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		ctx, cancel := context.WithCancel(context.Background())
		p := &processDouble{running: 100, final: confirmed("farol self-test\n")}
		done := make(chan CheckShellResult, 1)
		go func() { done <- h.check(ctx, p, ShellQuick) }()
		time.Sleep(shellPoll - time.Nanosecond)
		synctest.Wait()
		p.mu.Lock()
		reads := p.reads
		p.mu.Unlock()
		if reads != 1 {
			t.Fatal("read before 25 ms elapsed", reads)
		}
		cancel()
		out := <-done
		if out.Status != "unknown" || out.Code != "PROCESS_OUTCOME_UNKNOWN" || out.Handle != "handle" || p.reads != 1 {
			t.Fatal("cancelled wait", out, p.reads)
		}
	})
}

func TestValidGitVersionIsBoundedAndNotRepositoryProof(t *testing.T) {
	for _, value := range []string{"git version 2.45.0\n", "git version 2.39.3 (Apple Git-145)\n"} {
		if !validGitVersion([]byte(value)) {
			t.Fatal("valid version refused", value)
		}
	}
	for _, value := range []string{"", "git version \n", "git version unknown\n", "git version 2\nprivate\n", "git version 2\x00\n", "git version 2"} {
		if validGitVersion([]byte(value)) {
			t.Fatal("invalid version accepted", value)
		}
	}
	tooLong := append([]byte("git version 2"), make([]byte, 512)...)
	tooLong = append(tooLong, '\n')
	if validGitVersion(tooLong) || validGitVersion([]byte{'g', 'i', 't', ' ', 'v', 'e', 'r', 's', 'i', 'o', 'n', ' ', '2', 0xff, '\n'}) {
		t.Fatal("oversized or malformed output accepted")
	}
}

func TestShellFailureNamesItsCode(t *testing.T) {
	if (&ShellFailure{Code: "PROCESS_REFUSED"}).Error() != "PROCESS_REFUSED" {
		t.Fatal("failure message")
	}
}

func TestShellInputIsOneReadOnlyCommandPerKind(t *testing.T) {
	for kind, command := range map[ShellKind]string{ShellQuick: "printf 'farol self-test\\n'", ShellCancel: "/bin/sleep 30", ShellGitVersion: "git --version"} {
		if in := ShellInput(kind, "work"); in != (process.ShellInput{WorkspaceID: "work", RelativeCwd: ".", Command: command}) {
			t.Fatal(kind, in)
		}
	}
}
