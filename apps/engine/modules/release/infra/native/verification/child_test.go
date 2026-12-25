//go:build unix

package verification

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func (x *extraction) record(t *testing.T) lease.Lease {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(x.path, lease.File))
	if err != nil {
		t.Fatal(err)
	}
	l, ok := lease.Decode(data)
	if !ok {
		t.Fatalf("not a lease: %s", data)
	}
	return l
}

func TestTheLeaseNamesTheChildThatRan(t *testing.T) {
	b := newBench(t, []byte("archive"), wrote, "")
	x := b.begin(t)
	if first := x.record(t); first.Step != lease.Created || first.OwnerPID != int64(os.Getpid()) || first.Handle != b.handle {
		t.Fatalf("%+v", first)
	}
	if _, err := x.Extract(t.Context()); err != nil {
		t.Fatal(err)
	}
	l := x.record(t)
	if l.Step != lease.Listed || len(l.Children) != 1 || l.Children[0].Started == nil || *l.Children[0].Started != childStart {
		t.Fatalf("%+v", l)
	}
	if !l.Consistent(b.root, time.Now().UnixMilli()) {
		t.Fatalf("the lease does not hold together: %+v", l)
	}
}

func TestTheChildIsAnnouncedBeforeItExists(t *testing.T) {
	// The child itself reads the lease: it cannot be there before its announcement.
	b := newBench(t, []byte("archive"), `grep -c -e spawning -e spawned "$2/lease.json" >&2 && `+wrote, "")
	x := b.begin(t)
	_, stderr, err := x.run(t.Context(), func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, filepath.Join(x.path, extractorCopy), "", x.path)
	}, "PATH=/usr/bin:/bin")
	if err != nil || string(stderr) != "1\n" {
		t.Fatalf("%q %v", stderr, err)
	}
}

func TestAChildWithoutAStartIsListedWithoutOne(t *testing.T) {
	b := newBench(t, []byte("archive"), wrote, "")
	b.children = client.ProcessObservation{}
	x := b.begin(t)
	if _, err := x.Extract(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l := x.record(t); l.Step != lease.Listed || len(l.Children) != 1 || l.Children[0].Started != nil {
		t.Fatalf("%+v", l)
	}
}

func TestAnExtractorThatEndsBadlyLeavesNothing(t *testing.T) {
	for name, row := range map[string]struct {
		extractor string
		room      int64
		want      selection.Refusal
	}{
		"killed during extraction":    {`echo part >"$2/part"; kill -9 $$`, 1 << 40, selection.PackageMismatch},
		"it refuses":                  {`echo ARCHIVE_REFUSED:ARCHIVE_PATH_INVALID >&2; exit 1`, 0, selection.PackageMismatch},
		"no room left, by its error":  {`echo 'ARCHIVE_REFUSED:[Errno 28] x' >&2; exit 1`, 1 << 40, selection.DiskFull},
		"no room left, by the disk":   {`echo ARCHIVE_REFUSED:ARCHIVE_IO_FAILED >&2; exit 1`, 27, selection.DiskFull},
		"a bad disk with room enough": {`echo ARCHIVE_REFUSED:ARCHIVE_IO_FAILED >&2; exit 1`, 28, selection.PackageMismatch},
		"it hangs":                    {`exec sleep 60`, 1 << 40, selection.PackageMismatch},
		"it prints without end":       {`exec yes`, 1 << 40, selection.PackageMismatch},
		"the archive was exchanged":   {`cp "$1" "$1.x" && mv "$1.x" "$1" && ` + wrote, 1 << 40, selection.PackageMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, []byte("archive"), row.extractor, "")
			if name == "it hangs" {
				b.limit = 300 * time.Millisecond
			}
			b.system.free = func(string) (int64, error) { return row.room, nil }
			x := b.begin(t)
			started := time.Now()
			_, err := x.Extract(t.Context())
			expect(t, err, row.want, false)
			if took := time.Since(started); took > 30*time.Second {
				t.Errorf("it took %s", took)
			}
			if err := x.Remove(); err != nil || len(b.left(t)) != 0 {
				t.Errorf("%v, left %v", err, b.left(t))
			}
		})
	}
}

func TestACallerThatGivesUpEndsTheChild(t *testing.T) {
	b := newBench(t, []byte("archive"), "exec sleep 60", "")
	x := b.begin(t)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, err := x.Extract(ctx)
	expect(t, err, selection.Interrupted, false)
	if err := x.Remove(); err != nil {
		t.Error(err)
	}
}

func TestACancelBetweenTheChildrenIsNoVerdict(t *testing.T) {
	for name, change := range map[string]func(*extraction, context.CancelFunc){
		"before the verifier": func(_ *extraction, cancel context.CancelFunc) { cancel() },
		"while the tools are looked at again": func(x *extraction, cancel context.CancelFunc) {
			x.tools.Recheck = func(ctx context.Context) error {
				cancel()
				return ctx.Err()
			}
		},
		"as the verifier is started": func(x *extraction, cancel context.CancelFunc) {
			// The announcement asks for the time, right before the start.
			x.now = func() time.Time {
				cancel()
				return time.Now()
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, []byte("archive"), wrote, "")
			x := b.begin(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if _, err := x.Extract(ctx); err != nil {
				t.Fatal(err)
			}
			change(x, cancel)
			_, err := x.Measure(ctx, selection.Manifest{Version: "0.6.0", BuildVersion: "7", Channel: selection.Stable})
			expect(t, err, selection.Interrupted, false)
			if children := x.record(t).Children; len(children) != 1 {
				t.Errorf("the verifier ran: %+v", children)
			}
			if err := x.Remove(); err != nil || len(b.left(t)) != 0 {
				t.Errorf("%v, left %v", err, b.left(t))
			}
		})
	}
}

func TestAChildThatIsNotKnownToHaveEndedKeepsItsFiles(t *testing.T) {
	// What the script started outlives it and holds its output, so its end is not
	// known when the grace is over.
	b := newBench(t, []byte("archive"), `echo part >"$2/part"; sleep 5 & wait`, "")
	b.limit, b.grace = 300*time.Millisecond, 20*time.Millisecond
	x := b.begin(t)
	_, err := x.Extract(t.Context())
	expect(t, err, selection.Interrupted, true)
	expect(t, x.Remove(), selection.Interrupted, true)
	if _, err := os.Stat(filepath.Join(x.path, "part")); err != nil {
		t.Fatal(err)
	}
	// A later process finds the child at work and leaves it alone too.
	report := b.Cleanup(t.Context(), b.root)
	if len(report.Kept) != 1 || report.Kept[0] != (lease.Kept{Entry: x.path, Cause: lease.LiveOwner}) || report.Complete() {
		t.Fatalf("%+v", report)
	}
}

func TestTheVerifierIsAskedOnlyForWhatIsStillAdmitted(t *testing.T) {
	b := newBench(t, []byte("archive"), wrote, `printf '%s ' "$ELECTRON_RUN_AS_NODE" "$@"`)
	x := b.begin(t)
	m := selection.Manifest{Version: "0.6.0", BuildVersion: "7", Channel: selection.Stable}
	out, err := x.Measure(t.Context(), m)
	if want := "1 /verifier " + x.path + "/artifact.json " + x.path + "/Farol.app 0.6.0 7 github-stable "; err != nil || string(out) != want {
		t.Fatalf("%q %v, want %q", out, err, want)
	}
	x.tools.Recheck = func(context.Context) error { return download.Refuse(selection.PackageMismatch, download.ReasonVerify) }
	before := len(x.record(t).Children)
	_, err = x.Measure(t.Context(), m)
	expect(t, err, selection.PackageMismatch, false)
	if after := len(x.record(t).Children); after != before {
		t.Error("the verifier ran")
	}
}
