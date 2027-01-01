package scratch

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestTaskReadScratchCPUCloseUnknownAndMissingJoin(t *testing.T) {
	for _, joins := range []Joined{{}, {ClientsExited: true}, {CallsReturned: true}} {
		d := newDouble()
		q := NewWith("/app/tmp", d)
		_, err := q.Open(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		r, e := q.Close(context.Background(), joins)
		requireCode(t, e, JoinMissing)
		if r.Released || len(d.closed) != 0 {
			t.Fatal("unjoined pins closed")
		}
		calls := len(d.calls)
		r2, e2 := q.Close(context.Background(), bothJoined())
		if r2 != r || e2 != e || len(d.calls) != calls {
			t.Fatal("terminal refusal upgraded")
		}
	}
	d := newDouble()
	q := NewWith("/app/tmp", d)
	_, err := q.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d.paths[3] = "/changed"
	d.closeErrors[3] = true
	d.closeErrors[1] = true
	r, e := q.Close(context.Background(), bothJoined())
	requireCode(t, e, CloseUnknown)
	requireCode(t, e, Changed)
	var unknown *Failure
	if !errors.As(e, &unknown) || unknown.Code != CloseUnknown {
		t.Fatal("unknown descriptor release hidden by inspection failure", e)
	}
	if r.Released || r.Observation != Changed {
		t.Fatal(r)
	}
	requireCloses(t, d)
	closed := append([]int(nil), d.closed...)
	_, _ = q.Close(context.Background(), bothJoined())
	if !reflect.DeepEqual(closed, d.closed) {
		t.Fatal("unknown close retried")
	}
}

// What the clients left behind is theirs: it neither fails the release nor is
// looked at.
func TestTaskReadScratchCPUCloseKeepsWhatClientsLeft(t *testing.T) {
	d := newDouble()
	q := NewWith("/app/tmp", d)
	root, err := q.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d.nonempty = true
	r, err := q.Close(context.Background(), bothJoined())
	if err != nil || !r.Released || r.Child != root || r.Observation != "" {
		t.Fatal("a client's own files failed the release", r, err)
	}
	requireCloses(t, d)
}

func TestTaskReadScratchCPUUnopenedCloseIsTerminal(t *testing.T) {
	d := newDouble()
	q := NewWith("/app/tmp", d)
	r, err := q.Close(context.Background(), bothJoined())
	if err != nil || r != (Retention{Released: true}) || len(d.calls) != 0 {
		t.Fatal("unopened close performed work", r, err, d.calls)
	}
	_, err = q.Open(context.Background())
	requireCode(t, err, Closed)
}
