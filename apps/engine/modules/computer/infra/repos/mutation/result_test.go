package mutation

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
)

func terminalFixture(t *testing.T, out, errout []byte) (*Repo, *memory, process.Completion, mutation.Identity, string) {
	t.Helper()
	r, m, scope, intent := processFixture()
	v := terminalValue(out, errout)
	v.Scope, v.Intent = scope, intent
	processReceipt(t, processAdapter(t, r, scope), intent, repoport.Reserved)
	id := document.ProcessIdentity(scope, intent.OperationID)
	key, err := document.RecordKey(id)
	if err != nil {
		t.Fatal(err)
	}
	return r, m, v, id, key
}

func publishTerminal(t *testing.T, r *Repo, v process.Completion) string {
	t.Helper()
	published, err := r.PublishProcessTerminal(context.Background(), v)
	if err != nil || !mutation.SHA256(published) {
		t.Fatal("publish terminal", published, err)
	}
	return published
}

func sameTerminal(t *testing.T, a, b *process.Completion) {
	t.Helper()
	if a == nil || b == nil || a.Scope != b.Scope || a.Intent.Binding != b.Intent.Binding || a.Intent.Seal != b.Intent.Seal ||
		a.Intent.OperationID != b.Intent.OperationID || !a.Intent.Deadline.Equal(b.Intent.Deadline) || !reflect.DeepEqual(terminalMetadata(a.Observation), terminalMetadata(b.Observation)) ||
		!bytes.Equal(a.Observation.Stdout, b.Observation.Stdout) || !bytes.Equal(a.Observation.Stderr, b.Observation.Stderr) {
		t.Fatal("terminal result differs")
	}
}

func TestProcessTerminalRequiresOriginalExactReservation(t *testing.T) {
	for name, change := range processChanges() {
		for _, terminal := range []bool{false, true} {
			t.Run(name+map[bool]string{
				true:  "-terminal",
				false: "-reserved",
			}[terminal], func(t *testing.T) {
				r, m, v, _, key := terminalFixture(t, []byte("out"), []byte("err"))
				if terminal {
					publishTerminal(t, r, v)
				}
				before := bytes.Clone(m.files[key])
				creates, replaces := m.creates, m.replaces
				change(&v.Scope, &v.Intent)
				published, err := r.PublishProcessTerminal(context.Background(), v)
				code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
				if published != "" || m.creates != creates || m.replaces != replaces || !bytes.Equal(before, m.files[key]) || r.fenced {
					t.Fatal("binding conflict wrote or fenced")
				}
			})
		}
	}
	for _, name := range []string{"missing", "malformed", "cross-kind"} {
		t.Run(name, func(t *testing.T) {
			r, m, v, _, key := terminalFixture(t, []byte("out"), nil)
			want := "WORKSPACE_MUTATION_STATE_CORRUPT"
			switch name {
			case "missing":
				delete(m.files, key)
				want = "WORKSPACE_MUTATION_STATE_MISSING"
			case "malformed":
				m.files[key] = []byte("bad")
			case "cross-kind":
				_, _, state := connectorV3Fixture(t)
				raw, _ := document.Encode(state)
				m.files[key] = raw
			}
			creates, replaces := m.creates, m.replaces
			published, err := r.PublishProcessTerminal(context.Background(), v)
			code(t, err, want)
			if published != "" || m.creates != creates || m.replaces != replaces {
				t.Fatal("unbound output published")
			}
		})
	}
}

func TestProcessTerminalChangedResultImmutableAndConcurrentDuplicates(t *testing.T) {
	changes := map[string]func(*process.Completion){
		"handle":    func(v *process.Completion) { v.Observation.Handle += "2" },
		"exit":      func(v *process.Completion) { *v.Observation.ExitCode = 9 },
		"signal":    func(v *process.Completion) { v.Observation.ExitCode = nil; v.Observation.ExitSignal = 9 },
		"stdout":    func(v *process.Completion) { v.Observation.Stdout[0] ^= 1 },
		"stderr":    func(v *process.Completion) { v.Observation.Stderr[0] ^= 1 },
		"limit":     func(v *process.Completion) { v.Observation.OutputLimitReached = true },
		"cancel":    func(v *process.Completion) { v.Observation.CancelRequested = true },
		"timeout":   func(v *process.Completion) { v.Observation.TimedOut = true },
		"authority": func(v *process.Completion) { v.Observation.AuthorityLost = true },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			r, m, v, _, key := terminalFixture(t, []byte("out"), []byte("err"))
			publishTerminal(t, r, v)
			before := bytes.Clone(m.files[key])
			creates, replaces := m.creates, m.replaces
			change(&v)
			published, err := r.PublishProcessTerminal(context.Background(), v)
			code(t, err, "WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
			if published != "" || m.creates != creates || m.replaces != replaces || !bytes.Equal(before, m.files[key]) || r.fenced {
				t.Fatal("immutable result changed")
			}
		})
	}
	r, m, v, _, _ := terminalFixture(t, []byte("out"), []byte("err"))
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	digests := make(chan string, 16)
	for range 16 {
		wg.Go(func() { d, err := r.PublishProcessTerminal(context.Background(), v); errs <- err; digests <- d })
	}
	wg.Wait()
	close(errs)
	close(digests)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var first string
	for d := range digests {
		if first == "" {
			first = d
		}
		if d != first || !mutation.SHA256(d) {
			t.Fatal("concurrent digest mismatch")
		}
	}
	if m.creates != 3 || m.replaces != 1 {
		t.Fatal("concurrent duplicate wrote")
	}
}

// terminalFaultStore injects boundary losses at exact memory IO positions. It
// owns no second registry/journal and never exercises native storage or effects.
type terminalFaultStore struct {
	*memory
	afterChunkCreate   func(string) error
	afterRecordReplace func(string) error
	afterRecordRead    func(string, []byte) ([]byte, error)
	beforeCheck        func() error
}

func (s *terminalFaultStore) Create(key string, raw []byte) error {
	err := s.memory.Create(key, raw)
	if err == nil && s.afterChunkCreate != nil {
		err = s.afterChunkCreate(key)
	}
	return err
}

func (s *terminalFaultStore) Replace(key string, raw, previous []byte) error {
	err := s.memory.Replace(key, raw, previous)
	if err == nil && s.afterRecordReplace != nil {
		err = s.afterRecordReplace(key)
	}
	return err
}

func (s *terminalFaultStore) Read(key string) ([]byte, error) {
	raw, err := s.memory.Read(key)
	if err == nil && s.afterRecordRead != nil {
		return s.afterRecordRead(key, raw)
	}
	return raw, err
}

func (s *terminalFaultStore) Check() error {
	if s.beforeCheck != nil {
		if err := s.beforeCheck(); err != nil {
			return err
		}
	}
	return s.memory.Check()
}

func TestProcessTerminalPublicationLossPermanentlyFencesOriginalWriter(t *testing.T) {
	for _, name := range []string{"chunk-create-before-visible", "chunk-create-after-visible", "chunk-read-error", "chunk-missing", "chunk-crossed", "chunk-cancel", "chunk-host-fence", "next-chunk-check", "pre-CAS-loss", "CAS-before-visible", "CAS-after-visible", "CAS-cancel", "CAS-host-fence", "manifest-read-error", "manifest-missing", "manifest-crossed", "manifest-cancel", "manifest-host-fence", "final-chunk-loss", "late-check"} {
		t.Run(name, func(t *testing.T) {
			r, m, v, id, key := terminalFixture(t, bytes.Repeat([]byte("o"), 70000), []byte("err"))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := &terminalFaultStore{memory: m}
			r.disk = s
			lost := errors.New("injected loss")
			chunkCreated, replaced := false, false
			s.afterChunkCreate = func(k string) error {
				chunkCreated = true
				if name == "chunk-create-after-visible" {
					return lost
				}
				if name == "chunk-cancel" {
					cancel()
				}
				if name == "chunk-host-fence" {
					m.checkErr = lost
				}
				return nil
			}
			s.afterRecordReplace = func(k string) error {
				replaced = true
				if name == "CAS-after-visible" {
					return lost
				}
				if name == "CAS-cancel" {
					cancel()
				}
				if name == "CAS-host-fence" {
					m.checkErr = lost
				}
				return nil
			}
			chunkRead := false
			s.afterRecordRead = func(k string, raw []byte) ([]byte, error) {
				if chunkCreated && k != key && !replaced {
					chunkRead = true
					switch name {
					case "chunk-read-error":
						return nil, lost
					case "chunk-missing":
						return nil, nil
					case "chunk-crossed":
						return []byte("crossed"), nil
					case "pre-CAS-loss":
						m.files[key] = []byte("crossed reservation")
					}
				}
				if replaced && k == key {
					switch name {
					case "manifest-read-error":
						return nil, lost
					case "manifest-missing":
						return nil, nil
					case "manifest-crossed":
						return []byte("crossed"), nil
					case "manifest-cancel":
						cancel()
					case "manifest-host-fence":
						m.checkErr = lost
					}
				}
				if replaced && k != key && name == "final-chunk-loss" {
					return nil, lost
				}
				return raw, nil
			}
			checksAfterChunkRead, checksAfterReplace := 0, 0
			s.beforeCheck = func() error {
				if chunkRead && !replaced {
					checksAfterChunkRead++
					if name == "next-chunk-check" && checksAfterChunkRead == 2 {
						return lost
					}
				}
				if replaced {
					checksAfterReplace++
					if name == "late-check" && checksAfterReplace == 7 {
						return lost
					}
				}
				return nil
			}
			if name == "chunk-create-before-visible" {
				m.createErr = lost
			}
			if name == "CAS-before-visible" {
				m.replaceErr = lost
			}
			published, err := r.PublishProcessTerminal(ctx, v)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if published != "" || !r.fenced {
				t.Fatal("lost outcome not fenced")
			}
			reads, creates, replaces, checks := m.reads, m.creates, m.replaces, m.checks
			files := make(map[string][]byte)
			for k, raw := range m.files {
				files[k] = bytes.Clone(raw)
			}
			// Faults disappearing is never recovery authority; no retry/reload IO.
			s.afterChunkCreate, s.afterRecordReplace, s.afterRecordRead, s.beforeCheck = nil, nil, nil, nil
			m.createErr, m.replaceErr, m.readErr, m.checkErr = nil, nil, nil, nil
			_, err = r.PublishProcessTerminal(context.Background(), v)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, err = r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
				Identity: id,
				Client:   identity.ChatGPT,
			})
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, err = processAdapter(t, r, v.Scope).ReserveProcess(context.Background(), v.Intent)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, _, ordinary := fixture()
			_, err = r.AdmitMutation(context.Background(), ordinary)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			err = r.SaveMutation(context.Background(), ordinary)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, err = r.LoadMutation(context.Background(), ordinary.Binding().Identity)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if m.reads != reads || m.creates != creates || m.replaces != replaces || m.checks != checks || !reflect.DeepEqual(files, m.files) {
				t.Fatal("fenced writer retried or repaired")
			}
		})
	}
}

func TestProcessTerminalOrphanAndDuplicateConfirmationLossNeverRepair(t *testing.T) {
	for _, name := range []string{"orphan-identical", "orphan-crossed", "duplicate-missing-chunk", "duplicate-read-error", "duplicate-cancel"} {
		t.Run(name, func(t *testing.T) {
			r, m, v, id, _ := terminalFixture(t, []byte("out"), nil)
			_, chunks, _ := document.EncodeProcessTerminal(v)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if strings.HasPrefix(name, "orphan") {
				m.files[chunks[0].Key] = bytes.Clone(chunks[0].Raw)
				if name == "orphan-crossed" {
					m.files[chunks[0].Key] = []byte("bad")
				}
			} else {
				publishTerminal(t, r, v)
				if name == "duplicate-missing-chunk" {
					delete(m.files, chunks[0].Key)
				}
				if name == "duplicate-read-error" || name == "duplicate-cancel" {
					s := &terminalFaultStore{memory: m}
					r.disk = s
					s.afterRecordRead = func(k string, raw []byte) ([]byte, error) {
						if k == chunks[0].Key {
							if name == "duplicate-read-error" {
								return nil, errors.New("lost read")
							}
							cancel()
						}
						return raw, nil
					}
				}
			}
			creates, replaces := m.creates, m.replaces
			published, err := r.PublishProcessTerminal(ctx, v)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if published != "" || !r.fenced || m.replaces != replaces || m.creates != creates+map[bool]int{
				true:  1,
				false: 0,
			}[strings.HasPrefix(name, "orphan")] {
				t.Fatal("repair or duplicate write")
			}
			_, err = r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
				Identity: id,
				Client:   identity.ChatGPT,
			})
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
		})
	}
}

func TestProcessTerminalInvalidAndEarlyRefusalZeroOutputIO(t *testing.T) {
	for name, change := range terminalInvalidChanges() {
		t.Run(name, func(t *testing.T) {
			r, m, _ := fixture()
			v := terminalValue([]byte("out"), []byte("err"))
			change(&v)
			_, err := r.PublishProcessTerminal(context.Background(), v)
			code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
			if m.reads+m.creates+m.replaces+m.checks != 0 {
				t.Fatal("invalid value reached store")
			}
		})
	}
	for _, name := range []string{"nil-context", "cancel", "host-fence", "closed", "read-error", "ordinary-fence"} {
		t.Run(name, func(t *testing.T) {
			r, m, v, _, _ := terminalFixture(t, nil, nil)
			ctx := context.Background()
			want := "COMPUTER_MUTATION_STORE_UNAVAILABLE"
			switch name {
			case "nil-context":
				ctx = nil
				want = "WORKSPACE_MUTATION_CANCELLED"
			case "cancel":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
				want = "WORKSPACE_MUTATION_CANCELLED"
			case "host-fence":
				m.checkErr = errors.New("fence")
			case "closed":
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
			case "read-error":
				m.readErr = errors.New("lost read")
			case "ordinary-fence":
				r.fenced = true
				want = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
			}
			creates, replaces := m.creates, m.replaces
			_, err := r.PublishProcessTerminal(ctx, v)
			code(t, err, want)
			if m.creates != creates || m.replaces != replaces {
				t.Fatal("early refusal wrote")
			}
		})
	}
	var r *Repo
	_, err := r.PublishProcessTerminal(context.Background(), terminalValue(nil, nil))
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	_, err = r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
		Identity: document.ProcessIdentity(terminalValue(nil, nil).Scope, "op"),
		Client:   identity.ChatGPT,
	})
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	r, m, _ := fixture()
	_, err = r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
		Identity: mutation.Identity{},
		Client:   identity.ChatGPT,
	})
	code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
	if m.reads+m.creates+m.replaces+m.checks != 0 {
		t.Fatal("invalid read identity IO")
	}
}

// All result/codec evidence uses values and memory only, never native witnesses.
func terminalValue(stdout, stderr []byte) process.Completion {
	_, _, scope, intent := processFixture()
	code := 7
	return process.Completion{
		Scope:  scope,
		Intent: intent,
		Observation: process.Observation{
			Handle:            "handle",
			Root:              process.RootExited,
			Waited:            true,
			ExitCode:          &code,
			GroupCleanup:      process.CleanupConfirmed,
			DescendantCleanup: process.CleanupConfirmed,
			OutputDrained:     true,
			Stdout:            stdout,
			Stderr:            stderr,
			StdoutNext:        uint64(len(stdout)),
			StderrNext:        uint64(len(stderr)),
			StdoutBytes:       uint64(len(stdout)),
			StderrBytes:       uint64(len(stderr)),
		},
	}
}

// terminalMetadata is an observation without its output.
func terminalMetadata(o process.Observation) process.Observation {
	o.Stdout, o.Stderr = nil, nil
	return o
}

func terminalInvalidChanges() map[string]func(*process.Completion) {
	return map[string]func(*process.Completion){
		"running":             func(v *process.Completion) { v.Observation.Root = process.RootRunning },
		"root-unknown":        func(v *process.Completion) { v.Observation.Root = "unknown" },
		"not-waited":          func(v *process.Completion) { v.Observation.Waited = false },
		"missing-exit":        func(v *process.Completion) { v.Observation.ExitCode = nil },
		"negative-exit":       func(v *process.Completion) { *v.Observation.ExitCode = -1 },
		"large-exit":          func(v *process.Completion) { *v.Observation.ExitCode = 256 },
		"exit-and-signal":     func(v *process.Completion) { v.Observation.ExitSignal = 9 },
		"negative-signal":     func(v *process.Completion) { v.Observation.ExitCode = nil; v.Observation.ExitSignal = -1 },
		"large-signal":        func(v *process.Completion) { v.Observation.ExitCode = nil; v.Observation.ExitSignal = 129 },
		"group-pending":       func(v *process.Completion) { v.Observation.GroupCleanup = process.CleanupPending },
		"descendants-unknown": func(v *process.Completion) { v.Observation.DescendantCleanup = process.CleanupUnverified },
		"undrained":           func(v *process.Completion) { v.Observation.OutputDrained = false },
		"empty-handle":        func(v *process.Completion) { v.Observation.Handle = "" },
		"invalid-handle":      func(v *process.Completion) { v.Observation.Handle = "handle/other" },
		"long-handle":         func(v *process.Completion) { v.Observation.Handle = strings.Repeat("h", 161) },
		"stdout-offset":       func(v *process.Completion) { v.Observation.StdoutOffset = 1 },
		"stderr-offset":       func(v *process.Completion) { v.Observation.StderrOffset = 1 },
		"stdout-next":         func(v *process.Completion) { v.Observation.StdoutNext++ },
		"stderr-next":         func(v *process.Completion) { v.Observation.StderrNext++ },
		"stdout-bytes":        func(v *process.Completion) { v.Observation.StdoutBytes++ },
		"stderr-bytes":        func(v *process.Completion) { v.Observation.StderrBytes++ },
		"overflow":            func(v *process.Completion) { v.Observation.StdoutBytes = ^uint64(0) },
		"window-only":         func(v *process.Completion) { v.Observation.Stdout = v.Observation.Stdout[:1] },
		"combined-oversize": func(v *process.Completion) {
			v.Observation.Stdout = make([]byte, process.MaximumOutput)
			v.Observation.StdoutBytes, v.Observation.StdoutNext = process.MaximumOutput, process.MaximumOutput
		},
		"bad-scope":        func(v *process.Completion) { v.Scope.Host.LaunchDigest = "bad" },
		"scope-owner":      func(v *process.Completion) { v.Scope.OwnerID = "other" },
		"scope-host":       func(v *process.Completion) { v.Scope.Host.ConnectorGeneration = 0 },
		"scope-call":       func(v *process.Completion) { v.Scope.CallID = strings.Repeat("c", 121) },
		"scope-runtime":    func(v *process.Completion) { v.Scope.Host.RuntimeID = strings.Repeat("r", 121) },
		"intent-operation": func(v *process.Completion) { v.Intent.OperationID = "" },
		"intent-session":   func(v *process.Completion) { v.Intent.Binding.SessionID = strings.Repeat("s", 121) },
		"intent-seal":      func(v *process.Completion) { v.Intent.Seal.Digest = "bad" },
		"intent-workspace": func(v *process.Completion) { v.Intent.Seal.WorkspaceID = "" },
		"intent-root":      func(v *process.Completion) { v.Intent.Seal.Root = "/" },
		"intent-cwd":       func(v *process.Completion) { v.Intent.Seal.Cwd = "/other" },
		"intent-path":      func(v *process.Completion) { v.Intent.Seal.Cwd += "/.." },
		"intent-control":   func(v *process.Completion) { v.Intent.Seal.Cwd += "/\n" },
		"intent-device":    func(v *process.Completion) { v.Intent.Seal.RootIdentity.Device = "01" },
		"intent-inode":     func(v *process.Completion) { v.Intent.Seal.RootIdentity.Inode = "-1" },
		"intent-deadline":  func(v *process.Completion) { v.Intent.Deadline = time.Time{} },
	}
}
