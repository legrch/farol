package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// processDouble counts each process call of one check.
type processDouble struct {
	starts, confirms, reads, cancels int
	inputs                           []client.ShellInput
	confirmErr, readErr, cancelErr   error
	startErr                         error
	handles                          []string
}

func (p *processDouble) config(cancellable bool) ShellConfig {
	return ShellConfig{Input: client.ShellInput{WorkspaceID: "work", RelativeCwd: ".", Command: "cmd"}, Cancellable: cancellable,
		Start: func(_ context.Context, in client.ShellInput) (*processct.StartResponse, error) {
			p.starts++
			p.inputs = append(p.inputs, in)
			if p.startErr != nil {
				return nil, p.startErr
			}
			return &processct.StartResponse{OperationID: "op", Handle: "handle"}, nil
		},
		Confirm: func(context.Context) error { p.confirms++; return p.confirmErr },
		Read: func(_ context.Context, r processct.ReadRequest) (*processct.ReadResponse, error) {
			p.reads++
			p.handles = append(p.handles, r.Handle)
			if r.StdoutOffset != 0 || r.StderrOffset != 0 {
				return nil, errors.New("offset")
			}
			if p.readErr != nil {
				return nil, p.readErr
			}
			code := 0
			return &processct.ReadResponse{Handle: r.Handle, State: processct.Exited, RootState: processct.RootExited, Supervisor: processct.SupervisorExited, RootWaited: true, ExitCode: &code,
				GroupCleanup: processct.CleanupConfirmed, DescendantCleanup: processct.CleanupConfirmed, StdoutBase64: "eA==", StdoutNext: 1, StdoutBytes: 1, OutputDrained: true}, nil
		},
		Cancel: func(_ context.Context, handle string) (*processct.CancelResponse, error) {
			p.cancels++
			p.handles = append(p.handles, handle)
			if p.cancelErr != nil {
				return nil, p.cancelErr
			}
			return &processct.CancelResponse{Status: processct.CancelRequested}, nil
		}}
}

func shellCode(t *testing.T, err error) mutation.SelfTestShellFailure {
	t.Helper()
	var f *mutation.SelfTestShellFailure
	if !errors.As(err, &f) || f == nil {
		t.Fatal("unclassified", err)
	}
	return *f
}

func TestShellStartsAndCancelsItsOriginalProcessOnce(t *testing.T) {
	p := &processDouble{}
	s := NewShell(p.config(true))
	if _, err := s.Read(context.Background()); shellCode(t, err) != (mutation.SelfTestShellFailure{Code: "PROCESS_UNAVAILABLE", Refused: true}) || p.reads != 0 {
		t.Fatal("read before start")
	}
	if _, err := s.Cancel(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || p.cancels != 0 {
		t.Fatal("cancel before start")
	}
	copy := s
	started, err := copy.Start(context.Background())
	if err != nil || started.Handle != "handle" || p.starts != 1 || p.inputs[0] != (client.ShellInput{WorkspaceID: "work", RelativeCwd: ".", Command: "cmd"}) {
		t.Fatal("start", started, err)
	}
	if _, err := s.Start(context.Background()); shellCode(t, err) != (mutation.SelfTestShellFailure{Code: "PROCESS_SELF_TEST_ALREADY_ATTEMPTED", Refused: true}) || p.starts != 1 {
		t.Fatal("a copy started again")
	}
	if s.Bind(func(context.Context, client.ShellInput) (*processct.StartResponse, error) { return nil, nil }) {
		t.Fatal("bound after start")
	}
	read, err := s.Read(context.Background())
	if err != nil || read.Handle != "handle" || read.State != "exited" || read.GroupCleanup != "confirmed" || !read.RootWaited || *read.ExitCode != 0 || read.StdoutBase64 != "eA==" || p.confirms != 1 {
		t.Fatal("read", read, err)
	}
	ack, err := s.Cancel(context.Background())
	if err != nil || ack.Status != "requested" || p.cancels != 1 || p.confirms != 2 {
		t.Fatal("cancel", ack, err)
	}
	if _, err := copy.Cancel(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || p.cancels != 1 {
		t.Fatal("a copy cancelled again")
	}
	for _, h := range p.handles {
		if h != "handle" {
			t.Fatal("another handle", p.handles)
		}
	}
	// A check that is not cancellable never cancels.
	q := &processDouble{}
	quick := NewShell(q.config(false))
	if _, err := quick.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := quick.Cancel(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || q.cancels != 0 || q.confirms != 0 {
		t.Fatal("quick check cancelled")
	}
	// A failed confirmation still consumes the one cancellation.
	q = &processDouble{confirmErr: authority.Fail("CONNECTOR_STALE", "connector")}
	cancel := NewShell(q.config(true))
	if _, err := cancel.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := cancel.Cancel(context.Background()); shellCode(t, err) != (mutation.SelfTestShellFailure{Code: "CONNECTOR_STALE", Refused: true}) {
		t.Fatal("confirm refusal")
	}
	q.confirmErr = nil
	if _, err := cancel.Cancel(context.Background()); shellCode(t, err).Code != "PROCESS_UNAVAILABLE" || q.cancels != 0 {
		t.Fatal("cancel retried after a refused confirmation")
	}
	var zero Shell
	if zero.Bind(func(context.Context, client.ShellInput) (*processct.StartResponse, error) { return nil, nil }) {
		t.Fatal("zero shell bound")
	}
	for _, call := range []func() error{
		func() error { _, err := zero.Start(context.Background()); return err },
		func() error { _, err := zero.Read(context.Background()); return err },
		func() error { _, err := zero.Cancel(context.Background()); return err },
	} {
		if shellCode(t, call()).Code != "PROCESS_UNAVAILABLE" {
			t.Fatal("zero shell")
		}
	}
}

func TestShellBindsOnceBeforeStart(t *testing.T) {
	p := &processDouble{}
	s := NewShell(p.config(false))
	bound := 0
	start := func(context.Context, client.ShellInput) (*processct.StartResponse, error) {
		bound++
		return &processct.StartResponse{Handle: "bound"}, nil
	}
	if !s.Bind(start) || s.Bind(start) || s.Bind(nil) {
		t.Fatal("bind is not once")
	}
	started, err := s.Start(context.Background())
	if err != nil || started.Handle != "bound" || bound != 1 || p.starts != 0 {
		t.Fatal("bound start", started, err)
	}
}

func TestShellFailureClassifiesAsTheProcessOutcome(t *testing.T) {
	for _, c := range []struct {
		err  error
		want mutation.SelfTestShellFailure
	}{
		{&processct.Failure{Code: "PROCESS_UNAVAILABLE", Outcome: "refused", Retry: "never"}, mutation.SelfTestShellFailure{Code: "PROCESS_UNAVAILABLE", Refused: true}},
		{&processct.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Outcome: "outcome_unknown", Retry: "never"}, mutation.SelfTestShellFailure{Code: "PROCESS_OUTCOME_UNKNOWN"}},
		{&processct.Failure{Code: "X"}, mutation.SelfTestShellFailure{Code: "X", Refused: true}},
		{authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant"), mutation.SelfTestShellFailure{Code: "AUTHORITY_CAPABILITY_DENIED", Refused: true}},
		{errors.Join(authority.Fail("A", "s"), &processct.Failure{Code: "P", Outcome: "outcome_unknown"}), mutation.SelfTestShellFailure{Code: "P"}},
		{errors.New("lost"), mutation.SelfTestShellFailure{Code: "PROCESS_OUTCOME_UNKNOWN"}},
	} {
		if got := shellCode(t, shellFailure(c.err)); got != c.want {
			t.Fatal(c.err, got)
		}
	}
	p := &processDouble{startErr: errors.New("lost")}
	if _, err := NewShell(p.config(false)).Start(context.Background()); shellCode(t, err).Code != "PROCESS_OUTCOME_UNKNOWN" {
		t.Fatal("start error")
	}
}
