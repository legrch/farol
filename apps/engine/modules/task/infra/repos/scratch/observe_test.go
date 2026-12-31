package scratch

import (
	"context"
	"testing"
)

func TestTaskReadScratchCPUChangedOrNonemptyRetained(t *testing.T) {
	for _, kind := range []string{"named-child", "named-parent", "physical", "up", "metadata", "nonempty", "unknown", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			d := newDouble()
			q := NewWith("/app/tmp", d)
			root, err := q.Open(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			code := Changed
			switch kind {
			case "named-child":
				d.meta[4] = d.meta[3]
				m := d.meta[4]
				m.Inode = 40
				d.meta[4] = m
				d.entries[entry{2, d.childName}] = 4
			case "named-parent":
				d.meta[4] = d.meta[2]
				m := d.meta[4]
				m.Inode = 40
				d.meta[4] = m
				d.entries[entry{1, "tmp"}] = 4
			case "physical":
				d.paths[3] = "/elsewhere"
			case "up":
				d.parents[3] = 1
			case "metadata":
				m := d.meta[3]
				m.Mode |= 0040
				d.meta[3] = m
			case "nonempty":
				d.nonempty = true
				code = NonEmpty
			case "unknown":
				d.fail = "empty"
				code = Unavailable
			case "cancel":
				cancel()
				code = Unavailable
			}
			r, err := q.Close(ctx, bothJoined())
			requireCode(t, err, code)
			if r.Child != root || !r.Released || r.Observation != code {
				t.Fatal("original identity lost", r)
			}
			requireCloses(t, d)
		})
	}
}

func TestTaskReadScratchCPUScanBoundaryChanges(t *testing.T) {
	for _, kind := range []string{"rename", "cancel", "nonempty"} {
		t.Run(kind, func(t *testing.T) {
			d := newDouble()
			q := NewWith("/app/tmp", d)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d.onCall = func(op string) {
				if op == "empty" {
					switch kind {
					case "rename":
						d.paths[3] = "/changed"
					case "cancel":
						cancel()
					case "nonempty":
						d.nonempty = true
					}
				}
			}
			root, err := q.Open(ctx)
			if err == nil || root != (Root{}) {
				t.Fatal("scan boundary accepted")
			}
			_, _ = q.Close(context.Background(), bothJoined())
			requireCloses(t, d)
		})
	}
}

// A failed requalification is as sticky as a failed allocation: a namespace
// that looks right again never re-discloses the path.
func TestTaskReadScratchCPURequalificationFailureSticky(t *testing.T) {
	d := newDouble()
	q := NewWith("/app/tmp", d)
	root, err := q.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	original := d.paths[3]
	d.paths[3] = "/changed"
	_, err = q.Open(context.Background())
	requireCode(t, err, Changed)
	d.paths[3] = original
	calls := len(d.calls)
	again, e := q.Open(context.Background())
	if again != (Root{}) || e != err || len(d.calls) != calls {
		t.Fatal("requalification failure retried", root, again, e)
	}
	r, e := q.Close(context.Background(), bothJoined())
	requireCode(t, e, Changed)
	if !r.Released || r.Observation != Changed {
		t.Fatal(r)
	}
	requireCloses(t, d)
}
