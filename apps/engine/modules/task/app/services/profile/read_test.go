package profile

import (
	"context"
	"errors"
	"slices"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type fixtureReader struct{}

func (fixtureReader) ReadSelected(context.Context, bool) (*codex.SelectedThread, error) {
	return nil, nil
}

func readsFixture(t *testing.T, published bool) (*fixture, *fixtureSource, *Reads) {
	t.Helper()
	f, source := claimFixture(t)
	reads := &Reads{Published: published,
		Open: func() (*Service, func(store.SelectedScratch) ClaimCommand, error) {
			f.log("open")
			return f.service, func(root store.SelectedScratch) ClaimCommand {
				f.log("claim " + root.Path)
				return ClaimCommand{Origin: ownOrigin, Source: source}
			}, nil
		},
		Port: func(claimed any) clientport.SelectedReader {
			if claimed == nil {
				return nil
			}
			return fixtureReader{}
		},
	}
	return f, source, reads
}

func TestReadsOpenNothingWithoutAPublication(t *testing.T) {
	ctx := context.Background()
	f, _, reads := readsFixture(t, false)
	if source, err := reads.OpenSelected(ctx); source != nil || err != task.ErrUnavailable || len(f.calls) != 0 {
		t.Fatal(source, err, f.calls)
	}
	broken := errors.New("broken")
	reads.Published = true
	reads.Open = func() (*Service, func(store.SelectedScratch) ClaimCommand, error) { return nil, nil, broken }
	if source, err := reads.OpenSelected(ctx); source != nil || err != broken {
		t.Fatal("absent lifetime was retained", source, err)
	}
	// A lifetime returned beside an error is retained so that it gets closed.
	reads.Open = func() (*Service, func(store.SelectedScratch) ClaimCommand, error) { return f.service, nil, broken }
	source, err := reads.OpenSelected(ctx)
	if source == nil || err != broken {
		t.Fatal("opened lifetime was dropped", source, err)
	}
	if err = source.Close(ctx); err != nil || !slices.Equal(f.events, []string{"journal"}) {
		t.Fatal(err, f.events)
	}
}

func TestReadsClaimOneReadOverTheSelectedScratch(t *testing.T) {
	ctx := context.Background()
	f, source, reads := readsFixture(t, true)
	opened, err := reads.OpenSelected(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		out, err := opened.Select(ctx, store.SelectedScratch{Path: "/scratch"})
		if err != nil || out.Reader == nil || out.Unattempted {
			t.Fatal(out, err)
		}
	}
	if len(f.opened) != 1 || source.calls != 1 || !slices.Contains(f.calls, "claim /scratch") {
		t.Fatal("read was claimed twice or over another scratch", f.calls)
	}
	if err = opened.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

// Only an unavailable refusal that preceded every client attempt says so.
func TestReadsSayWhetherAClientWasAttempted(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		seal        error
		reader      error
		want        error
		unattempted bool
	}{
		"before":  {seal: task.ErrUnavailable, want: task.ErrUnavailable, unattempted: true},
		"unknown": {seal: task.ErrUnknown, want: task.ErrUnknown},
		"after":   {reader: errors.New("broken"), want: task.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			_, source, reads := readsFixture(t, true)
			source.sealErr, source.reader = c.seal, c.reader
			opened, err := reads.OpenSelected(ctx)
			if err != nil {
				t.Fatal(err)
			}
			out, err := opened.Select(ctx, store.SelectedScratch{})
			if err != c.want || out.Reader != nil || out.Unattempted != c.unattempted {
				t.Fatal(out, err)
			}
		})
	}
}
