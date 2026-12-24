package filesystem

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

func replaceFixture() (*Mutable, *fakeMutationFS, mutation.Write) {
	m, f := fakeMutable()
	f.work.children["note.md"] = f.file("old")
	hash := payloadHash([]byte("old"))
	return m, f, mutation.Write{RelativePath: "note.md", Content: "new", ExpectedSHA256: &hash}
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
			_, err := m.Mutate(ctx, fakeRequest(mutation.Write{RelativePath: "note.md", Content: "new"}))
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
func TestMutationInjectedUnknownParentMkdirAcknowledgement(t *testing.T) {
	m, f := fakeMutable()
	f.onMkdir = func(string) error { return errors.New("lost mkdir ACK") }
	_, err := m.Mutate(context.Background(), fakeRequest(mutation.Write{RelativePath: "nested/note.md", Content: "new"}))
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if f.mkdirs != 1 || f.links != 0 || f.swaps != 0 || f.unlinks != 0 {
		t.Fatal("uncertain parent attempt repeated")
	}
}

// Only the in-memory inode/syscall model and real application producers run.
// There are no native directory, Store, process or connector-socket effects.
type parentBoundaryFS struct {
	*fakeMutationFS
	beforeMkdir func(string)
}

func (f parentBoundaryFS) mkdir(parent int, name string, mode uint32) error {
	f.beforeMkdir(name)
	return f.fakeMutationFS.mkdir(parent, name, mode)
}

func TestMutationParentPublicationPureWithdrawalAtMkdir(t *testing.T) {
	for _, route := range []string{"settings", "connector"} {
		t.Run(route, func(t *testing.T) {
			m, f, owners, journal, execute := publicationFixture(t, route, "create", "nested/deeper/note.md")
			var withdrawn chan struct{}
			m.fs = parentBoundaryFS{fakeMutationFS: f, beforeMkdir: func(name string) {
				if name != "nested" {
					t.Fatal("a later directory reached mkdir after withdrawal")
				}
				// Exactly after validation, before the modeled visible mkdir.
				if owners.access.TryLock() {
					owners.withdrawn = true
					owners.access.Unlock()
					t.Error("withdrawal completed before mkdir effect")
					return
				}
				if owners.connector && owners.execution.TryLock() {
					owners.execution.Unlock()
					t.Error("execution gate released before mkdir")
				}
				withdrawn = make(chan struct{})
				attempted := make(chan struct{})
				go func() { close(attempted); owners.withdraw(); close(withdrawn) }()
				<-attempted
			}}
			f.onSync = func(_ *fakeNode) error {
				// Force withdrawal to finish after this authorized mkdir, before
				// another parent or the target file can be published. Sync is out
				// of the owner gate, so this join also detects an overlong gate.
				if withdrawn != nil {
					<-withdrawn
				}
				if !owners.access.TryLock() {
					t.Fatal("directory sync held owner gate")
				}
				owners.access.Unlock()
				return nil
			}
			_ = execute()
			if journal.record == nil || journal.record.Phase() != mutation.OutcomeUnknown || f.mkdirs != 1 || f.links+f.swaps != 0 {
				t.Fatal("partial directory effect lost, repeated or completed after withdrawal")
			}
			nested := f.work.children["nested"]
			if nested == nil || len(nested.children) != 0 {
				t.Fatal("authorized parent lost or later path created")
			}
			_ = execute()
			if journal.admissions != 1 || journal.saves != 1 || f.mkdirs != 1 {
				t.Fatal("partial effect retried")
			}
		})
	}
}

func TestMutationParentPublicationPureRechecksWithdrawnAuthority(t *testing.T) {
	m, f := fakeMutable()
	request := fakeRequest(mutation.Write{RelativePath: "nested/note.md", Content: "new"})
	checks := 0
	withdrawn := false
	request.BeforePublish = func(context.Context) error {
		checks++
		if checks == 2 {
			withdrawn = true
		} // Withdrawal after the old pre-mkdir validation.
		return nil
	}
	request.WithPublication = func(_ context.Context, publish func() error) error {
		if withdrawn {
			return authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-approval")
		}
		return publish()
	}
	_, err := m.Mutate(context.Background(), request)
	nativeCode(t, err, "COMPUTER_APPROVAL_NOT_FOUND")
	if f.mkdirs != 0 || f.links+f.swaps != 0 || f.work.children["nested"] != nil {
		t.Fatal("directory after withdrawn authority")
	}
}

func TestMutationParentPublicationPureGuardFailuresNeverRetry(t *testing.T) {
	for _, name := range []string{"known refusal", "unknown mkdir", "lost guard ACK", "repeated guard", "late guard"} {
		t.Run(name, func(t *testing.T) {
			m, f := fakeMutable()
			request := fakeRequest(mutation.Write{RelativePath: "nested/note.md", Content: "new"})
			var late func() error
			if name == "known refusal" {
				f.onMkdir = func(string) error { return unix.EACCES }
			}
			if name == "unknown mkdir" {
				f.onMkdir = func(string) error { return errors.New("unknown mkdir ACK") }
			}
			request.WithPublication = func(_ context.Context, publish func() error) error {
				switch name {
				case "lost guard ACK":
					_ = publish()
					return errors.New("lost guard ACK")
				case "repeated guard":
					_ = publish()
					return publish()
				case "late guard":
					late = publish
					return nil
				}
				return publish()
			}
			_, err := m.Mutate(context.Background(), request)
			want := "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
			if name == "known refusal" || name == "late guard" {
				want = "WORKSPACE_PATH_REFUSED"
			}
			nativeCode(t, err, want)
			if late != nil && late() == nil {
				t.Fatal("late mkdir callback accepted")
			}
			attempts := 1
			if name == "late guard" {
				attempts = 0
			}
			if f.mkdirs != attempts || f.links+f.swaps != 0 || f.unlinks != 0 {
				t.Fatal("directory attempt replayed or evidence removed")
			}
		})
	}
}

func TestMutationParentPublicationPurePreparationOutsideOwnerGate(t *testing.T) {
	for _, route := range []string{"settings", "connector"} {
		t.Run(route, func(t *testing.T) {
			_, f, owners, journal, execute := publicationFixture(t, route, "create", "nested/note.md")
			f.onMkdir = func(name string) error {
				if name == "nested" {
					if owners.access.TryLock() {
						owners.access.Unlock()
						t.Fatal("workspace mkdir unguarded")
					}
				} else if !owners.access.TryLock() {
					t.Fatal("private staging mkdir held owner gate")
				} else {
					owners.access.Unlock()
				}
				return nil
			}
			f.onSync = func(*fakeNode) error {
				if !owners.access.TryLock() {
					t.Fatal("preparation/sync held owner gate")
				}
				owners.access.Unlock()
				return nil
			}
			if err := execute(); err != nil {
				t.Fatal(err)
			}
			if journal.record.Phase() != mutation.Completed || f.mkdirs != 2 || f.links != 1 {
				t.Fatal("nested create failed")
			}
		})
	}
}

// An edit that would lose what the owner has on the file is a refusal: the
// target stays and the stage goes.
func TestMutationInjectedMetadataRefusalChangesNothing(t *testing.T) {
	for name, fault := range map[string]func(*fakeMutationFS){
		"before staging": func(f *fakeMutationFS) { f.inspectFault = notKept() },
		"on the stage":   func(f *fakeMutationFS) { f.privateFault = notKept() },
		"while copying":  func(f *fakeMutationFS) { f.keepFault = notKept() },
		"while sealing":  func(f *fakeMutationFS) { f.sealFault = notKept() },
	} {
		t.Run(name, func(t *testing.T) {
			m, f, op := replaceFixture()
			original := f.work.children["note.md"]
			fault(f)
			_, err := m.Mutate(context.Background(), fakeRequest(op))
			nativeCode(t, err, "WORKSPACE_METADATA_NOT_KEPT")
			if f.swaps != 0 || f.work.children["note.md"] != original || string(original.data) != "old" || stageOf(f) != nil {
				t.Fatal("a refused edit left an effect")
			}
			if name == "before staging" && f.mkdirs != 0 {
				t.Fatal("staged before the file was inspected")
			}
		})
	}
}

// A default access list on the folder can take from the owner the mode the
// stage was created with. The stage gets it again and keeps its special bits,
// among them the group a new file takes.
func TestMutationInjectedStageGetsItsModeBack(t *testing.T) {
	for name, given := range map[string]uint32{"not searchable": 0600, "set-group-ID": unix.S_ISGID | 0600} {
		t.Run(name, func(t *testing.T) {
			m, f, op := replaceFixture()
			var stage *fakeNode
			f.openFault = func(parent int, name string, _ int) error {
				if stageName(name) && stage == nil {
					stage = f.handles[parent].children[name]
					stage.v.mode = unix.S_IFDIR | given
				}
				return nil
			}
			if _, err := m.Mutate(context.Background(), fakeRequest(op)); err != nil {
				t.Fatal(err)
			}
			if got := stage.v.mode & 07777; got != given&07000|0700 || stageOf(f) != nil {
				t.Fatalf("stage mode %o", got)
			}
		})
	}
}

// A stage its owner cannot even open holds nothing: it is removed.
func TestMutationInjectedUnopenableStageIsRemoved(t *testing.T) {
	m, f, op := replaceFixture()
	f.openFault = func(_ int, name string, _ int) error {
		if stageName(name) {
			return unix.EACCES
		}
		return nil
	}
	_, err := m.Mutate(context.Background(), fakeRequest(op))
	nativeCode(t, err, "WORKSPACE_PATH_REFUSED")
	if stageOf(f) != nil || string(f.work.children["note.md"].data) != "old" {
		t.Fatal("a refused edit left an effect")
	}
}

// The stage is made private before it holds anything.
func TestMutationInjectedStageIsPrivateBeforeContent(t *testing.T) {
	m, f, op := replaceFixture()
	if _, err := m.Mutate(context.Background(), fakeRequest(op)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.privated, []int{0}) {
		t.Fatal("entries in the stage when it was made private:", f.privated)
	}
}

// A new file has nothing to keep.
func TestMutationInjectedNewFileInspectsNothing(t *testing.T) {
	m, f := fakeMutable()
	f.inspectFault, f.privateFault, f.keepFault, f.sealFault = notKept(), notKept(), notKept(), notKept()
	if _, err := m.Mutate(context.Background(), fakeRequest(mutation.Write{RelativePath: "note.md", Content: "new"})); err != nil {
		t.Fatal(err)
	}
}
