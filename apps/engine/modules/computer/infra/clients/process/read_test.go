package process

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// These tests construct only Child/done in memory. They never spawn, wait an OS
// process, inspect a PID, signal, probe, schedule a timer or use a provider.
func TestChildCompletionExistingDoneChannel(t *testing.T) {
	done := make(chan struct{})
	c := &Child{done: done}
	result := make(chan error, 1)
	go func() { result <- c.WaitForCompletion(context.Background()) }()
	select {
	case err := <-result:
		t.Fatal("completion returned before notification", err)
	default:
	}
	close(done)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := c.WaitForCompletion(context.Background()); err != nil || c.finished || c.waited || c.drained {
		t.Fatal("done observation invented root/output/cleanup facts", err)
	}
}

func TestChildCompletionContextCancellation(t *testing.T) {
	c := &Child{done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- c.WaitForCompletion(ctx) }()
	cancel()
	if err := <-result; err == nil {
		t.Fatal("cancelled notification became success")
	}
	close(c.done)
	if err := c.WaitForCompletion(ctx); err == nil {
		t.Fatal("closed done overrode an already cancelled context")
	}
}

func TestChildCompletionMissingNotificationFailsClosed(t *testing.T) {
	for _, c := range []*Child{nil, {}} {
		var failure *domain.NativeFailure
		if err := c.WaitForCompletion(context.Background()); !errors.As(err, &failure) || !failure.Unknown {
			t.Fatal("missing notification did not remain unknown", err)
		}
	}
	if err := (&Child{done: make(chan struct{})}).WaitForCompletion(nil); err == nil {
		t.Fatal("nil context accepted")
	}
}

type completionLateContext struct {
	context.Context
	calls int
}

func (c *completionLateContext) Err() error {
	c.calls++
	if c.calls > 1 {
		return context.Canceled
	}
	return nil
}

func TestChildCompletionLateContextAfterDoneRefuses(t *testing.T) {
	done := make(chan struct{})
	close(done)
	ctx := &completionLateContext{Context: context.Background()}
	if err := (&Child{done: done}).WaitForCompletion(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("late cancellation after completion escaped", err)
	}
}

func TestFullOutputKeepsBothTailsAcrossWraps(t *testing.T) {
	c := &Child{full: true}
	out, diag := streamWriter{child: c}, streamWriter{
		child:  c,
		stderr: true,
	}
	diag.Write([]byte("diagnostic"))
	block := make([]byte, process.MaximumOutput+9)
	for i := range block {
		block[i] = byte(i % 251)
	}
	out.Write(block)
	out.Write([]byte("end"))
	for _, tail := range []bool{false, true} {
		o, err := c.Read(t.Context(), process.Window{Tail: tail})
		if err != nil || o.OutputLimitReached || o.StdoutDropped != process.MaximumOutput/2+12 || string(o.Stderr) != "diagnostic" || len(o.Stdout) != process.WindowBytes {
			t.Fatal("wrong bounds", err)
		}
		start := int(o.StdoutDropped)
		if tail {
			start = len(block) + 3 - process.WindowBytes
		}
		if string(o.Stdout) != string(append(block, []byte("end")...)[start:start+process.WindowBytes]) {
			t.Fatal("wrong retained window")
		}
	}
}

func TestCacheReleaseNeedsKnownSettlement(t *testing.T) {
	for _, mode := range []string{"settled", "unknown-control", "missing-group", "unknown-supervisor", "undrained", "unknown-wait"} {
		t.Run(mode, func(t *testing.T) {
			code := 1
			root := &ownedDouble{result: make(chan waited, 1)}
			releases := 0
			child := &Child{
				process:       root,
				supervisor:    process.SupervisorRunning,
				root:          process.RootRunning,
				done:          make(chan struct{}),
				signalUnknown: mode == "unknown-control",
				releaseCaches: func() { releases++ },
			}
			root.result <- waited{result: exit{
				Code:             &code,
				Waited:           mode != "unknown-wait",
				Drained:          mode != "undrained",
				supervisorExited: mode != "unknown-supervisor",
				groupGone:        mode != "missing-group",
			}}
			child.wait()
			if (mode == "settled" && releases != 1) || (mode != "settled" && releases != 0) {
				t.Fatalf("releases: %d", releases)
			}
		})
	}
}

// These CPU tests start no OS child and perform no signal or PID lookup. Stream
// doubles exercise the actual witness; they do not qualify native EOF/no-fork.
func TestCommandOutputDrainedExitErrorWithoutEOF(t *testing.T) {
	cmd := &exec.Cmd{
		Stdout: io.Discard,
		Stderr: io.Discard,
	}
	if commandOutputDrained(cmd, &exec.ExitError{}) {
		t.Fatal("ExitError hid missing independent stdout/stderr EOF evidence")
	}
}

func drainedCommand(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := &exec.Cmd{
		Stdout: &drainWitness{writer: io.Discard},
		Stderr: &drainWitness{writer: io.Discard},
	}
	for _, writer := range []io.Writer{cmd.Stdout, cmd.Stderr} {
		if _, err := io.Copy(writer, struct {
			io.Reader
		}{bytes.NewReader([]byte{0, 255, 'A'})}); err != nil {
			t.Fatal(err)
		}
	}
	return cmd
}

func TestCommandOutputDrainedRequiresBothIndependentCopies(t *testing.T) {
	for _, waitErr := range []error{nil, &exec.ExitError{}} {
		if !commandOutputDrained(drainedCommand(t), waitErr) {
			t.Fatal("independent EOF lost behind root exit", waitErr)
		}
	}
	cases := map[string]func(*exec.Cmd){
		"missing-stdout":      func(c *exec.Cmd) { c.Stdout = io.Discard },
		"missing-stderr":      func(c *exec.Cmd) { c.Stderr = io.Discard },
		"stdout-not-copied":   func(c *exec.Cmd) { c.Stdout = &drainWitness{writer: io.Discard} },
		"stderr-not-copied":   func(c *exec.Cmd) { c.Stderr = &drainWitness{writer: io.Discard} },
		"shared-pipe-witness": func(c *exec.Cmd) { c.Stderr = c.Stdout },
		"typed-nil":           func(c *exec.Cmd) { c.Stderr = (*drainWitness)(nil) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			cmd := drainedCommand(t)
			change(cmd)
			if commandOutputDrained(cmd, &exec.ExitError{}) {
				t.Fatal("missing independent copy became drained")
			}
		})
	}
	for _, err := range []error{exec.ErrWaitDelay, io.ErrClosedPipe, syscall.EPIPE, errors.New("unknown Wait")} {
		if commandOutputDrained(drainedCommand(t), err) {
			t.Fatal("unknown or bounded-drain failure became success", err)
		}
	}
	if commandOutputDrained(nil, nil) {
		t.Fatal("missing command became drained")
	}
}

type drainErrorReader struct {
	err error
}

func (r drainErrorReader) Read([]byte) (int, error) { return 0, r.err }

type drainErrorWriter struct {
	err error
}

func (w drainErrorWriter) Write([]byte) (int, error) { return 0, w.err }

type drainShortWriter struct{}

func (drainShortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

type drainFinalReader struct{}

func (drainFinalReader) Read(p []byte) (int, error) { return copy(p, []byte{0, 255, 'E'}), io.EOF }

func TestDrainWitnessEOFRequiresSuccessfulRetainedCopy(t *testing.T) {
	var retained bytes.Buffer
	w := &drainWitness{writer: &retained}
	if n, err := io.Copy(w, drainFinalReader{}); n != 3 || err != nil || !w.drained() || !bytes.Equal(retained.Bytes(), []byte{0, 255, 'E'}) {
		t.Fatal("last bytes with EOF were not retained", n, err)
	}
	for name, fixture := range map[string]struct {
		reader io.Reader
		writer io.Writer
	}{
		"read-failure":      {drainErrorReader{io.ErrUnexpectedEOF}, io.Discard},
		"forced-pipe-close": {drainErrorReader{os.ErrClosed}, io.Discard},
		"collector-failure": {drainFinalReader{}, drainErrorWriter{io.ErrClosedPipe}},
		"short-write":       {drainFinalReader{}, drainShortWriter{}},
		"nil-collector":     {drainFinalReader{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := &drainWitness{writer: fixture.writer}
			if _, err := io.Copy(w, fixture.reader); err == nil || w.drained() {
				t.Fatal("read/retention error counted as drain", err)
			}
		})
	}
	// WriterTo bypasses ReaderFrom: output bytes alone still grant no EOF.
	bypassed := &drainWitness{writer: io.Discard}
	if _, err := io.Copy(bypassed, bytes.NewReader([]byte("output"))); err != nil || bypassed.drained() {
		t.Fatal("optimized WriteTo invented EOF", err)
	}
	unobserved := &drainWitness{writer: io.Discard}
	if _, err := unobserved.Write([]byte("output")); err != nil || unobserved.drained() {
		t.Fatal("Write alone invented EOF", err)
	}
	if _, err := w.ReadFrom(bytes.NewReader(nil)); err == nil || w.drained() {
		t.Fatal("second copier reused a completed witness", err)
	}
}

func TestDirectLeafDrainDoesNotConfirmDescendants(t *testing.T) {
	for _, signal := range []bool{false, true} {
		cmd := drainedCommand(t)
		code := 7
		result := exit{
			Code:    &code,
			Waited:  true,
			Drained: commandOutputDrained(cmd, &exec.ExitError{}),
		}
		if signal {
			result.Code, result.Signal = nil, 9
		}
		root := &ownedDouble{result: make(chan waited, 1)}
		root.result <- waited{result: result}
		child := &Child{
			handle:  "synthetic-leaf",
			process: root,
			done:    make(chan struct{}),
		}
		child.wait()
		observed, err := child.Read(context.Background(), process.Window{})
		if err != nil || !observed.Waited || !observed.OutputDrained || observed.GroupCleanup != process.CleanupUnverified || observed.DescendantCleanup != process.CleanupUnverified {
			t.Fatal("direct leaf drain promoted cohort cleanup", observed, err)
		}
		if receipt, err := child.Cancel(context.Background()); err != nil || receipt.Status != process.CancelStatusAlreadyTerminal || root.killCount() != 0 {
			t.Fatal("post-wait cancellation signalled a replacement identity", receipt, err)
		}
	}
}

func TestDrainWitnessIncompleteMemoryPipeStaysUnverified(t *testing.T) {
	reader, writer := io.Pipe() // Memory pipe only, no OS descriptor or process.
	defer reader.Close()
	defer writer.Close()
	w := &drainWitness{writer: io.Discard}
	done := make(chan error, 1)
	go func() { _, err := io.Copy(w, reader); done <- err }()
	if _, err := writer.Write([]byte{0, 255, 'P'}); err != nil {
		t.Fatal(err)
	}
	if w.drained() {
		t.Fatal("pending pipe EOF became drained")
	}
	if err := writer.CloseWithError(os.ErrClosed); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, os.ErrClosed) || w.drained() {
		t.Fatal("forced pipe closure became EOF", err)
	}
}
