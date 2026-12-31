package scratch

import (
	"context"
	"reflect"
	"sync"
	"testing"
)

func TestTaskReadScratchCPUAllocationFailuresSticky(t *testing.T) {
	for _, phase := range []string{"openRoot", "openParent", "stat", "statRoot", "statEntry", "physical", "name", "mkdir", "openChild", "empty"} {
		t.Run(phase, func(t *testing.T) {
			d := newDouble()
			d.fail = phase
			q := NewWith("/app/tmp", d)
			root, err := q.Open(context.Background())
			requireCode(t, err, Unavailable)
			if root != (Root{}) {
				t.Fatal("failed allocation disclosed path")
			}
			calls := len(d.calls)
			d.fail = ""
			_, e := q.Open(context.Background())
			if e != err || len(d.calls) != calls {
				t.Fatal("failure retried")
			}
			r, e := q.Close(context.Background(), bothJoined())
			requireCode(t, e, Unavailable)
			if !r.Released {
				t.Fatal(r)
			}
			requireCloses(t, d)
			if (phase == "openChild" || phase == "empty") && (!r.Created || r.Child.Path == "") {
				t.Fatal("lost failed/unknown artifact", r)
			}
		})
	}
}

func TestTaskReadScratchCPURefusesParentAndChild(t *testing.T) {
	for _, kind := range []string{"parent-owner", "parent-shared", "symlink", "parent-inode", "physical-alias", "child-mode", "child-owner", "child-device", "name", "collision"} {
		t.Run(kind, func(t *testing.T) {
			d := newDouble()
			switch kind {
			case "parent-owner":
				m := d.meta[2]
				m.UID = 502
				d.meta[2] = m
			case "parent-shared":
				m := d.meta[2]
				m.Mode |= 0020
				d.meta[2] = m
			case "symlink":
				m := d.meta[2]
				m.Mode = 0120777
				d.meta[2] = m
			case "parent-inode":
				m := d.meta[2]
				m.Inode = 0
				d.meta[2] = m
			case "physical-alias":
				d.paths[2] = "/APP/tmp"
			case "name":
				d.childName = "../../elsewhere"
			case "collision":
				d.entries[entry{2, d.childName}] = 4
			default:
				d.onCall = func(op string) {
					if op == "openChild" {
						m := d.meta[3]
						switch kind {
						case "child-mode":
							m.Mode |= 0040
						case "child-owner":
							m.UID = 502
						case "child-device":
							m.Device = 8
						}
						d.meta[3] = m
					}
				}
			}
			q := NewWith("/app/tmp", d)
			root, err := q.Open(context.Background())
			if err == nil || root != (Root{}) {
				t.Fatal("unqualified path returned", root, err)
			}
			calls := len(d.calls)
			_, e := q.Open(context.Background())
			if e != err || len(d.calls) != calls {
				t.Fatal("refusal retried")
			}
			_, _ = q.Close(context.Background(), bothJoined())
			requireCloses(t, d)
			if kind == "collision" && d.entries[entry{2, d.childName}] != 4 {
				t.Fatal("preexisting child adopted")
			}
		})
	}
}

func TestTaskReadScratchCPUCancellationAllocationAndConcurrentOwner(t *testing.T) {
	for _, phase := range []string{"initial", "mkdir", "openChild"} {
		t.Run(phase, func(t *testing.T) {
			d := newDouble()
			q := NewWith("/app/tmp", d)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if phase == "initial" {
				cancel()
			} else {
				d.onCall = func(op string) {
					if op == phase {
						cancel()
					}
				}
			}
			root, err := q.Open(ctx)
			if err == nil || root != (Root{}) {
				t.Fatal("cancelled allocation accepted")
			}
			calls := len(d.calls)
			_, e := q.Open(context.Background())
			if e != err || len(d.calls) != calls {
				t.Fatal("cancelled attempt retried")
			}
			_, _ = q.Close(context.Background(), bothJoined())
			requireCloses(t, d)
		})
	}
	d := newDouble()
	q := NewWith("/app/tmp", d)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := q.Open(context.Background()); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := q.Close(context.Background(), bothJoined()); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if !reflect.DeepEqual(d.opened, []int{0, 1, 2, 3}) {
		t.Fatal("concurrent allocation", d.opened)
	}
	requireCloses(t, d)
}

func TestTaskReadScratchCPUDescriptorAndIdentityBoundaries(t *testing.T) {
	for _, test := range []struct {
		name string
		code Code
		edit func(*double)
	}{
		// The child must be a new directory, never an alias of its own parent.
		{"child-is-parent", Refused, func(d *double) {
			d.onCall = func(op string) {
				if _, made := d.meta[3]; made && op == "statEntry" {
					d.meta[3] = d.meta[2]
				}
			}
		}},
		// The opened descriptor must be the entry that was just inspected.
		{"swapped-between-inspect-and-open", Changed, func(d *double) {
			d.onCall = func(op string) {
				if op == "openParent" {
					m := d.meta[1]
					m.Inode = 40
					d.meta[1] = m
				}
			}
		}},
		{"negative-child-descriptor", Refused, func(d *double) {
			d.entries[entry{0, "app"}] = -1
			d.meta[-1] = d.meta[1]
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := newDouble()
			test.edit(d)
			q := NewWith("/app/tmp", d)
			root, err := q.Open(context.Background())
			requireCode(t, err, test.code)
			if root != (Root{}) {
				t.Fatal("unqualified path returned")
			}
			_, _ = q.Close(context.Background(), bothJoined())
			for _, fd := range d.closed {
				if fd < 0 {
					t.Fatal("closed a descriptor never opened", d.closed)
				}
			}
		})
	}
}
