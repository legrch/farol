package process

import (
	"context"
	"errors"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"testing"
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
		var failure *processsvc.NativeFailure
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
	out, diag := output{child: c}, output{child: c, stderr: true}
	diag.Write([]byte("diagnostic"))
	block := make([]byte, processsvc.MaximumOutput+9)
	for i := range block {
		block[i] = byte(i % 251)
	}
	out.Write(block)
	out.Write([]byte("end"))
	for _, tail := range []bool{false, true} {
		o, err := c.Read(t.Context(), processsvc.Window{Tail: tail})
		if err != nil || o.OutputLimitReached || o.StdoutDropped != processsvc.MaximumOutput/2+12 || string(o.Stderr) != "diagnostic" || len(o.Stdout) != processsvc.WindowBytes {
			t.Fatal("wrong bounds", err)
		}
		start := int(o.StdoutDropped)
		if tail {
			start = len(block) + 3 - processsvc.WindowBytes
		}
		if string(o.Stdout) != string(append(block, []byte("end")...)[start:start+processsvc.WindowBytes]) {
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
			child := &Child{process: root, supervisor: processsvc.SupervisorRunning, root: processsvc.RootRunning, done: make(chan struct{}),
				signalUnknown: mode == "unknown-control", releaseCaches: func() { releases++ }}
			root.result <- waited{result: exit{Code: &code, Waited: mode != "unknown-wait", Drained: mode != "undrained", supervisorExited: mode != "unknown-supervisor", groupGone: mode != "missing-group"}}
			child.wait()
			if (mode == "settled" && releases != 1) || (mode != "settled" && releases != 0) {
				t.Fatalf("releases: %d", releases)
			}
		})
	}
}
