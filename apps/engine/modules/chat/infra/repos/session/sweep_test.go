//go:build darwin || linux

package session

import (
	"slices"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// swept holds a live task, a closed one, one of another product binding, one
// that may not be deleted and a directory no session explains.
func swept(t *testing.T) (*Repo, map[string]session.Binding) {
	t.Helper()
	s := opened(t, root(t))
	bound := map[string]session.Binding{}
	for _, task := range []string{"live", "closed", "foreign", "held"} {
		bound[task] = otherBinding(task)
		check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
			Next:  session.New(bound[task]),
			Grant: nil,
		}))
	}
	got, err := s.AdmitAttempt(ctx, session.Admission{
		Binding:     bound["held"],
		SourceEpoch: 1,
		Request:     asked,
	})
	check(t, err)
	if got.Grant == nil {
		t.Fatal(got)
	}
	check(t, s.directory(s.layout.Tasks()+"/"+strings.Repeat("0", 64)))
	return s, bound
}

// An unread registry is not an empty one.
func TestSweepsNothingWithoutALoadedRegistry(t *testing.T) {
	s, bound := swept(t)
	before := files(t, s.layout.Root)
	for _, unread := range []Inventory{{}, {Tasks: []string{"live"}}} {
		got, err := s.SweepTasks(ctx, repoport.SweepTasksParams{
			Live:       unread,
			BindingFor: func(task string) session.Binding { return bound[task] },
		})
		check(t, err)
		if len(got.Deleted) != 0 || got.Unreadable != 0 || len(got.Failed) != 0 {
			t.Errorf("%+v", got)
		}
	}
	if len(files(t, s.layout.Root)) != len(before) {
		t.Error("records are gone")
	}
}

func TestSweepsOnlyTheExactContextOfAClosedTask(t *testing.T) {
	s, bound := swept(t)
	product := func(task string) session.Binding {
		out := bound[task]
		if task == "foreign" {
			out.ProviderProfileID = "this-product"
		}
		return out
	}
	live := Inventory{
		Loaded: true,
		Tasks:  []string{"live"},
	}
	got, err := s.SweepTasks(ctx, repoport.SweepTasksParams{
		Live:       live,
		BindingFor: product,
	})
	check(t, err)
	if !slices.Equal(got.Deleted, []string{"closed"}) || !slices.Equal(got.Failed, []string{"held"}) || got.Unreadable != 1 {
		t.Errorf("%+v", got)
	}
	for _, task := range []string{"live", "foreign", "held"} {
		if storedSession, err := s.FindSession(ctx, bound[task]); storedSession == nil || err != nil {
			t.Error(task, storedSession != nil, err)
		}
	}
	again, err := s.SweepTasks(ctx, repoport.SweepTasksParams{
		Live:       live,
		BindingFor: product,
	})
	check(t, err)
	if len(again.Deleted) != 0 {
		t.Errorf("%+v", again)
	}
}
