package agent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

func TestPrepareProvesTheAskingCodexAndThenTheManagedOne(t *testing.T) {
	w := newWorld()
	got, err := w.capability(t).Prepare(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Program.Path != served.Path || got.Program.SHA256 != served.SHA256 || got.Server != w.server {
		t.Fatal(got)
	}
	want := clientport.CodexHost{
		Executable: saved.Path,
		SHA256:     saved.SHA256,
		Socket:     codex.ControlSocket(home),
		Home:       home,
	}
	if len(w.asked) != 1 || w.asked[0] != want || w.budget != 40*time.Second {
		t.Fatal(w.asked, w.budget)
	}
	if len(w.calls) != 3 || w.calls[0] != "select "+saved.Path || w.calls[1] != "ensure" || w.calls[2] != "select "+served.Path {
		t.Fatal(w.calls)
	}
}

func TestPrepareRefusesAManagedProgramThatIsNotProven(t *testing.T) {
	notDelegable := &domain.CodexFailure{Code: codex.InterruptLacking}
	for name, c := range map[string]struct {
		managed codex.Probed
		err     error
		code    string
	}{
		"not delegable": {err: notDelegable, code: codex.InterruptLacking},
		"other path": {
			managed: codex.Probed{
				Path:   saved.Path,
				SHA256: served.SHA256,
			},
			code: codex.Incompatible,
		},
		"other contents": {
			managed: codex.Probed{
				Path:   served.Path,
				SHA256: saved.SHA256,
			},
			code: codex.Incompatible,
		},
	} {
		w := newWorld()
		w.selected = func(_ context.Context, expected codex.Expected) (codex.Probed, error) {
			if expected == served {
				return c.managed, c.err
			}
			return codex.Probed{
				Path:   expected.Path,
				SHA256: expected.SHA256,
			}, nil
		}
		_, err := w.capability(t).Projects(context.Background())
		var failure *domain.CodexFailure
		if !errors.As(err, &failure) || failure.Code != c.code || w.count("attach") != 0 {
			t.Error(name, err)
		}
	}
}

func TestPermissionWithdrawnAfterTheFirstProofStartsNoServer(t *testing.T) {
	for name, change := range map[string]func(*publication.AgentFacts){
		"commands":        func(f *publication.AgentFacts) { f.Grant.FullShell = false },
		"approval":        func(f *publication.AgentFacts) { f.Grant.Generation++ },
		"host":            func(f *publication.AgentFacts) { f.Host.SHA256 = "other" },
		"host generation": func(f *publication.AgentFacts) { f.HostGeneration++ },
	} {
		w := newWorld()
		w.selected = func(_ context.Context, expected codex.Expected) (codex.Probed, error) {
			w.change(change)
			return codex.Probed{
				Path:   expected.Path,
				SHA256: expected.SHA256,
			}, nil
		}
		_, err := w.capability(t).Prepare(context.Background())
		if !errors.Is(err, domain.ErrUnavailable) || w.count("ensure") != 0 {
			t.Error(name, err, w.calls)
		}
	}
}

func TestTheBudgetCutsAPreparation(t *testing.T) {
	w := newWorld()
	entered, _ := w.held()
	agents := w.capability(t)
	first := ask(t, context.Background(), agents)
	await(t, entered)
	w.mu.Lock()
	expire := w.expired
	w.mu.Unlock()
	expire()
	if got := await(t, first); !errors.Is(got.err, domain.ErrUnavailable) || w.count("select "+served.Path) != 0 {
		t.Fatal(got.err, w.calls)
	}
}
