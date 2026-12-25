//go:build unix

package verification

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
)

func TestLeasesAreTheTextOfTheDesktop(t *testing.T) {
	all := cases(t)
	owner := lease.Child{PID: all.Owner.PID, Started: &all.Owner.Start, StartedAt: &all.Owner.StartedAt}
	for _, row := range all.Leases {
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		w := newWriter(root, lease.New(owner, all.Handle, nil, all.Created), (*os.File).Write)
		err = w.publish()
		for _, step := range row.Steps {
			switch step.Do {
			case "announce":
				err = errors.Join(err, w.revise(w.lease.Announce(step.At)))
			case "list":
				err = errors.Join(err, w.revise(w.lease.List(step.PID, step.At)))
			case "identify":
				err = errors.Join(err, w.revise(w.lease.Identify(lease.Child{PID: step.PID, Started: &step.Start, StartedAt: &step.StartedAt}, step.At)))
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if data, err := root.ReadFile(lease.File); err != nil || string(data) != row.Text {
			t.Errorf("%s: %v\n%s\nwant\n%s", row.Name, err, data, row.Text)
		}
		if file, err := root.Open("."); err != nil {
			t.Error(err)
		} else if names, err := file.Readdirnames(-1); err != nil || strings.Join(names, " ") != lease.File {
			t.Errorf("%s left %v, %v", row.Name, names, err)
		}
	}
}

func TestARevisionThatFailsLeavesTheLastWholeOne(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := ownStart
	w := newWriter(root, lease.New(lease.Child{PID: 5000, Started: &start}, "/root/a.zip", nil, 1), (*os.File).Write)
	if err := w.publish(); err != nil {
		t.Fatal(err)
	}
	w.write = func(f *os.File, p []byte) (int, error) {
		count, _ := f.Write(p[:10])
		return count, unix.ENOSPC
	}
	if err := w.revise(w.lease.Announce(2)); !errors.Is(err, unix.ENOSPC) || w.lease.Step != lease.Created {
		t.Fatalf("%v, %s", err, w.lease.Step)
	}
	data, err := root.ReadFile(lease.File)
	if l, ok := lease.Decode(data); err != nil || !ok || l.Step != lease.Created {
		t.Fatalf("%s %v", data, err)
	}
}

func TestTheStartOfThisProcessIsRead(t *testing.T) {
	e := New(nil, nil)
	child, present, err := e.start(t.Context(), int64(os.Getpid()))
	if _, unsupported := probe.New(os.Getpid()); unsupported != nil {
		// Without a process table there is no owner to name, and so no folder.
		if err == nil || present {
			t.Fatalf("%+v %t", child, present)
		}
		return
	}
	if err != nil || !present || child.Started == nil {
		t.Fatalf("%+v %t %v", child, present, err)
	}
	if at := child.StartedAt; at != nil && time.Since(time.UnixMilli(*at)).Abs() > time.Hour {
		t.Fatalf("this process started at %s", time.UnixMilli(*at))
	}
	if _, _, err := e.start(t.Context(), 1<<40); err == nil {
		t.Fatal("a process id that cannot be is known")
	}
}
