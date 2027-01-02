package filesystem

import (
	"context"
	"errors"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func replaceFixture() (*Mutable, *fakeMutationFS, mutation.Write) {
	m, f := fakeMutable()
	f.work.children["note.md"] = f.file("old")
	hash := digest.Of([]byte("old"))
	return m, f, mutation.Write{
		RelativePath:   "note.md",
		Content:        "new",
		ExpectedSHA256: &hash,
	}
}
func TestMutationInjectedGuardedUndoAtMostOnce(t *testing.T) {
	m, f, op := replaceFixture()
	foreign := f.file("foreign")
	f.beforeSwap = func(n int) {
		if n == 1 {
			f.work.children["note.md"] = foreign
		}
	}
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_MUTATION_CONFLICT")
	if f.swaps != 2 || f.work.children["note.md"] != foreign || stageOf(f) != nil {
		t.Fatal("failed guarded restore")
	}
}
func TestMutationInjectedNewerSavePreventsUndoAndRetainsDisplaced(t *testing.T) {
	m, f, op := replaceFixture()
	foreign, newer := f.file("foreign"), f.file("newer")
	f.beforeSwap = func(n int) {
		if n == 1 {
			f.work.children["note.md"] = foreign
		}
	}
	f.afterSwap = func(n int) {
		if n == 1 {
			f.work.children["note.md"] = newer
		}
	}
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if f.swaps != 1 || f.work.children["note.md"] != newer || stageOf(f) == nil || stageOf(f).children["candidate"] != foreign {
		t.Fatal("newer save overwritten or displaced lost")
	}
}
func TestMutationInjectedUndoFailureOrChangedCandidateRetainsStage(t *testing.T) {
	for _, name := range []string{"lost undo", "changed candidate", "newer save during undo"} {
		t.Run(name, func(t *testing.T) {
			m, f, op := replaceFixture()
			foreign := f.file("foreign")
			f.beforeSwap = func(n int) {
				if n == 1 {
					f.work.children["note.md"] = foreign
				}
				if n == 2 && name == "newer save during undo" {
					f.work.children["note.md"] = f.file("newer")
				}
			}
			f.swapFault = func(n int) error {
				if n == 2 && name == "lost undo" {
					return errors.New("lost ACK")
				}
				return nil
			}
			f.afterSwap = func(n int) {
				if n == 1 && name == "changed candidate" {
					node := f.work.children["note.md"]
					node.data = []byte("changed")
					node.v.size = 7
					node.v.mtime++
				}
			}
			_, err := m.Mutate(context.Background(), fakeRequest(op))
			nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if f.swaps != 2 || stageOf(f) == nil || stageOf(f).children["candidate"] == nil || f.unlinks != 0 {
				t.Fatal("repeated undo/deleted unowned object")
			}
		})
	}
}
func TestMutationInjectedDisplacedPreimageInPlaceChange(t *testing.T) {
	m, f, op := replaceFixture()
	original := f.work.children["note.md"]
	f.beforeSwap = func(n int) {
		if n == 1 {
			original.data = []byte("foreign")
			original.v.size = 7
			original.v.mtime++
		}
	}
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_MUTATION_CONFLICT")
	if f.swaps != 2 || f.work.children["note.md"] != original || string(original.data) != "foreign" {
		t.Fatal("lost in-place original")
	}
}
func TestMutationInjectedNoWeakSwapFallback(t *testing.T) {
	m, f, op := replaceFixture()
	f.swapFault = func(int) error { return unix.ENOTSUP }
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
	if f.swaps != 1 || f.links != 0 || string(f.work.children["note.md"].data) != "old" || stageOf(f) != nil {
		t.Fatal("fallback/cleanup mismatch")
	}
}
func TestMutationInjectedPostPublicationUncertaintyNeverCleanRefusal(t *testing.T) {
	for _, name := range []string{"create unlink", "stage removal", "directory sync", "final changed bytes", "stage substitution", "cancel"} {
		t.Run(name, func(t *testing.T) {
			m, f := fakeMutable()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.afterLink = func() {
				switch name {
				case "final changed bytes":
					n := f.work.children["note.md"]
					n.data = []byte("bad")
					n.v.mtime++
				case "stage substitution":
					f.work.children[".farol-mutation-0123456789abcdef"] = f.directory(0700)
				case "cancel":
					cancel()
				}
			}
			f.onUnlink = func(_ int, _ string, dir bool) error {
				if name == "create unlink" && !dir || name == "stage removal" && dir {
					return unix.EIO
				}
				return nil
			}
			f.onSync = func(n *fakeNode) error {
				if name == "directory sync" && n == f.work && f.links == 1 {
					return unix.EIO
				}
				return nil
			}
			_, err := m.Mutate(ctx, fakeRequest(mutation.Write{
				RelativePath: "note.md",
				Content:      "new",
			}))
			nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if f.links != 1 || f.swaps != 0 {
				t.Fatal("effect count")
			}
			if name == "create unlink" && (stageOf(f) == nil || stageOf(f).children["candidate"] == nil || f.unlinks != 1) {
				t.Fatal("lost retained stage/retried unlink")
			}
		})
	}
}
func TestMutationInjectedLostFirstPublicationAcknowledgement(t *testing.T) {
	m, f, op := replaceFixture()
	f.swapFault = func(int) error { return errors.New("unknown syscall ACK") }
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if f.swaps != 1 || f.unlinks != 0 || stageOf(f) == nil {
		t.Fatal("unknown attempt retried/cleaned")
	}
}

func TestMutationInjectedValidSwapThenNewerSaveRetainsOriginal(t *testing.T) {
	m, f, op := replaceFixture()
	original := f.work.children["note.md"]
	newer := f.file("newer")
	f.afterSwap = func(n int) {
		if n == 1 {
			f.work.children["note.md"] = newer
		}
	}
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if f.swaps != 1 || f.work.children["note.md"] != newer || stageOf(f) == nil || stageOf(f).children["candidate"] != original || f.unlinks != 0 {
		t.Fatal("lost original/newer save")
	}
}

// kept is what a finished attempt left in its stage: "" when the stage is gone.
func kept(f *fakeMutationFS) string {
	stage := stageOf(f)
	if stage == nil {
		return ""
	}
	if left := stage.children["candidate"]; left != nil {
		return string(left.data)
	}
	return "an empty stage"
}

// Another writer that meets a replacement after the exchange: the answer is
// unknown, never a success, and whatever is not ours stays where it is.
func TestMutationInjectedReplacementMeetsAnotherWriter(t *testing.T) {
	before := func(r *clientport.MutationRequest, meet func()) {
		r.WithPublication = func(_ context.Context, publish func() error) error { meet(); return publish() }
	}
	after := func(r *clientport.MutationRequest, meet func()) {
		r.WithPublication = func(_ context.Context, publish func() error) error { err := publish(); meet(); return err }
	}
	discarding := func(f *fakeMutationFS, meet func()) {
		f.onUnlink = func(_ int, name string, _ bool) error {
			if name == "candidate" {
				meet()
			}
			return nil
		}
	}
	for _, c := range []struct {
		name   string
		meet   func(*fakeMutationFS, *clientport.MutationRequest)
		target string
		stage  string
	}{
		{"writes into the published file", func(f *fakeMutationFS, _ *clientport.MutationRequest) {
			f.afterSwap = func(int) {
				node := f.work.children["note.md"]
				node.data = append(node.data, " and more"...)
				node.v.size = int64(len(node.data))
				node.v.mtime++
			}
		}, "new and more", ""},
		{"replaces the target while the original is discarded", func(f *fakeMutationFS, _ *clientport.MutationRequest) {
			discarding(f, func() { f.work.children["note.md"] = f.file("newer") })
		}, "newer", ""},
		{"replaces the checked original in the stage", func(f *fakeMutationFS, r *clientport.MutationRequest) {
			after(r, func() { stageOf(f).children["candidate"] = f.file("foreign") })
		}, "new", "foreign"},
		{"replaces the stage before it is removed", func(f *fakeMutationFS, _ *clientport.MutationRequest) {
			discarding(f, func() {
				planted := f.directory(0700)
				planted.children["candidate"] = f.file("planted")
				f.work.children[".farol-mutation-0123456789abcdef"] = planted
			})
		}, "new", "planted"},
		{"moves the target away before the undo", func(f *fakeMutationFS, _ *clientport.MutationRequest) {
			f.beforeSwap = func(int) { f.work.children["note.md"] = f.file("foreign") }
			f.afterSwap = func(int) { delete(f.work.children, "note.md") }
		}, "", "foreign"},
		{"replaces the candidate and the target before the exchange", func(f *fakeMutationFS, r *clientport.MutationRequest) {
			before(r, func() {
				stageOf(f).children["candidate"] = f.file("foreign")
				f.work.children["note.md"] = f.file("newer")
			})
		}, "newer", "foreign"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f, op := replaceFixture()
			r := fakeRequest(op)
			c.meet(f, &r)
			receipt, err := m.Mutate(context.Background(), r)
			nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			target := ""
			if node := f.work.children["note.md"]; node != nil {
				target = string(node.data)
			}
			if receipt != nil || target != c.target || kept(f) != c.stage || f.swaps > 1 {
				t.Fatalf("receipt %v, target %q, stage %q, %d exchanges", receipt, target, kept(f), f.swaps)
			}
		})
	}
}

// Another writer that meets a new file: its file is never overwritten, and
// folders that were made for ours are an effect.
func TestMutationInjectedCreateMeetsAnotherWriter(t *testing.T) {
	for _, c := range []struct {
		name string
		path string
		code string
	}{
		{"in an existing folder", "note.md", "WORKSPACE_MUTATION_CONFLICT"},
		{"in a folder made for it", "nested/note.md", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f := fakeMutable()
			folder := func() *fakeNode {
				if nested := f.work.children["nested"]; nested != nil {
					return nested
				}
				return f.work
			}
			competing := f.file("competing")
			m.fs = boundaryMutationFS{
				fakeMutationFS: f,
				beforeEffect:   func() { folder().children["note.md"] = competing },
			}
			receipt, err := m.Mutate(context.Background(), fakeRequest(mutation.Write{
				RelativePath: c.path,
				Content:      "new",
			}))
			nativeCode(t, err, c.code)
			if receipt != nil || f.links != 1 || len(folder().children) != 1 || folder().children["note.md"] != competing || string(competing.data) != "competing" {
				t.Fatal("the other writer's file was lost, or a stage stayed", folder().children)
			}
		})
	}
	t.Run("in the stage after the link", func(t *testing.T) {
		m, f := fakeMutable()
		f.afterLink = func() { stageOf(f).children["candidate"] = f.file("foreign") }
		_, err := m.Mutate(context.Background(), fakeRequest(mutation.Write{
			RelativePath: "note.md",
			Content:      "new",
		}))
		nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
		if string(f.work.children["note.md"].data) != "new" || kept(f) != "foreign" || f.unlinks != 0 {
			t.Fatal("a foreign object was removed", kept(f))
		}
	})
}

// A candidate replaced before it is checked is not published. One replaced
// after that check is a residual that mutation.md names: it is never a success.
func TestMutationInjectedSubstitutedCandidateIsNoSuccess(t *testing.T) {
	m, f := fakeMutable()
	f.onSync = func(n *fakeNode) error {
		if n.children == nil {
			stageOf(f).children["candidate"] = f.file("foreign")
		}
		return nil
	}
	op := mutation.Write{
		RelativePath: "note.md",
		Content:      "new",
	}
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if f.links != 0 || f.work.children["note.md"] != nil || kept(f) != "foreign" {
		t.Fatal("published or removed what is not ours")
	}
	created, over := fakeMutable()
	replaced, held, edit := replaceFixture()
	for name, late := range map[string]struct {
		m  *Mutable
		f  *fakeMutationFS
		op mutation.Write
	}{
		"create":  {created, over, op},
		"replace": {replaced, held, edit},
	} {
		t.Run(name, func(t *testing.T) {
			r := fakeRequest(late.op)
			r.WithPublication = func(_ context.Context, publish func() error) error {
				stageOf(late.f).children["candidate"] = late.f.file("foreign")
				return publish()
			}
			receipt, err := late.m.Mutate(context.Background(), r)
			nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if receipt != nil || late.f.links+late.f.swaps != 1 || late.f.unlinks != 0 {
				t.Fatal("repeated, or cleaned up after a foreign object")
			}
		})
	}
}
