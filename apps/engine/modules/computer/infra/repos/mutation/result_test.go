package mutation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func terminalFixture(t *testing.T, out, errout []byte) (*Repository, *memory, processsvc.TerminalResult, domain.Identity, string) {
	t.Helper()
	r, m, scope, intent := processFixture()
	v := terminalValue(out, errout)
	v.Scope, v.Intent = scope, intent
	processReceipt(t, processAdapter(t, r, scope), intent, processsvc.Reserved)
	id := processIdentity(scope, intent.OperationID)
	key, err := recordKey(id)
	if err != nil {
		t.Fatal(err)
	}
	return r, m, v, id, key
}
func publishTerminal(t *testing.T, r *Repository, v processsvc.TerminalResult) string {
	t.Helper()
	digest, err := r.PublishProcessTerminal(context.Background(), v)
	if err != nil || !domain.SHA256(digest) {
		t.Fatal("publish terminal", digest, err)
	}
	return digest
}
func sameTerminal(t *testing.T, a, b *processsvc.TerminalResult) {
	t.Helper()
	if a == nil || b == nil || a.Scope != b.Scope || a.Intent.Binding != b.Intent.Binding || a.Intent.Seal != b.Intent.Seal ||
		a.Intent.OperationID != b.Intent.OperationID || !a.Intent.Deadline.Equal(b.Intent.Deadline) || !reflect.DeepEqual(terminalMetadata(a.Observation), terminalMetadata(b.Observation)) ||
		!bytes.Equal(a.Observation.Stdout, b.Observation.Stdout) || !bytes.Equal(a.Observation.Stderr, b.Observation.Stderr) {
		t.Fatal("terminal result differs")
	}
}
func TestProcessTerminalFullOutputRoundTripAndNoop(t *testing.T) {
	for _, test := range []struct {
		name           string
		stdout, stderr int
	}{
		{"empty", 0, 0}, {"one-byte", 1, 0}, {"chunk-boundary", processOutputChunkBytes, 0},
		{"above-64-KiB", 70001, 39001}, {"four-MiB-stdout", processsvc.MaximumOutput, 0},
		{"four-MiB-stderr", 0, processsvc.MaximumOutput}, {"four-MiB-129-chunks", processsvc.MaximumOutput - 1, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			size := test.stdout + test.stderr
			out := make([]byte, size)
			for n := range out {
				out[n] = byte(n)
			}
			r, m, v, id, key := terminalFixture(t, out[:test.stdout], out[test.stdout:])
			original := v.Clone()
			digest := publishTerminal(t, r, v)
			if digest != processSHA256(m.files[key]) {
				t.Fatal("digest is not exact manifest hash")
			}
			creates, replaces := m.creates, m.replaces
			for _, raw := range m.files {
				if len(raw) > maxRecordBytes {
					t.Fatal("per-record limit widened")
				}
			}
			wantChunks := (len(v.Observation.Stdout)+processOutputChunkBytes-1)/processOutputChunkBytes + (len(v.Observation.Stderr)+processOutputChunkBytes-1)/processOutputChunkBytes
			if creates != wantChunks+1 || replaces != 1 {
				t.Fatal("unexpected publications", creates, replaces)
			}
			if publishTerminal(t, r, original) != digest || m.creates != creates || m.replaces != replaces {
				t.Fatal("identical result wrote")
			}
			if len(v.Observation.Stdout) > 0 {
				v.Observation.Stdout[0] ^= 1
			}
			if len(v.Observation.Stderr) > 0 {
				v.Observation.Stderr[0] ^= 1
			}
			*v.Observation.ExitCode = 99
			got, err := r.LoadProcessTerminal(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			sameTerminal(t, &original, got)
			if len(got.Observation.Stdout) > 0 {
				got.Observation.Stdout[0] ^= 1
			}
			if len(got.Observation.Stderr) > 0 {
				got.Observation.Stderr[0] ^= 1
			}
			*got.Observation.ExitCode = 22
			again, err := r.LoadProcessTerminal(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			sameTerminal(t, &original, again)
			if m.creates != creates || m.replaces != replaces {
				t.Fatal("load wrote")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			// Independent memory lifetime proves the format only, not native reopen.
			got, err = newRepository(m).LoadProcessTerminal(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			sameTerminal(t, &original, got)
		})
	}
}
func TestProcessTerminalSignalAndAllMetadataBinding(t *testing.T) {
	r, m, v, id, _ := terminalFixture(t, []byte("out"), []byte("err"))
	v.Observation.ExitCode, v.Observation.ExitSignal = nil, 9
	v.Observation.OutputLimitReached, v.Observation.CancelRequested, v.Observation.TimedOut, v.Observation.AuthorityLost = true, true, true, true
	publishTerminal(t, r, v)
	got, err := r.LoadProcessTerminal(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	sameTerminal(t, &v, got)
	if m.creates != 3 || m.replaces != 1 {
		t.Fatal("unexpected signal publications")
	}
}
func TestProcessTerminalRequiresOriginalExactReservation(t *testing.T) {
	for name, change := range processChanges() {
		for _, terminal := range []bool{false, true} {
			t.Run(name+map[bool]string{true: "-terminal", false: "-reserved"}[terminal], func(t *testing.T) {
				r, m, v, _, key := terminalFixture(t, []byte("out"), []byte("err"))
				if terminal {
					publishTerminal(t, r, v)
				}
				before := bytes.Clone(m.files[key])
				creates, replaces := m.creates, m.replaces
				change(&v.Scope, &v.Intent)
				digest, err := r.PublishProcessTerminal(context.Background(), v)
				code(t, err, "WORKSPACE_MUTATION_BINDING_MISMATCH")
				if digest != "" || m.creates != creates || m.replaces != replaces || !bytes.Equal(before, m.files[key]) || r.fenced {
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
				raw, _ := encode(state)
				m.files[key] = raw
			}
			creates, replaces := m.creates, m.replaces
			digest, err := r.PublishProcessTerminal(context.Background(), v)
			code(t, err, want)
			if digest != "" || m.creates != creates || m.replaces != replaces {
				t.Fatal("unbound output published")
			}
		})
	}
}
func TestProcessTerminalChangedResultImmutableAndConcurrentDuplicates(t *testing.T) {
	changes := map[string]func(*processsvc.TerminalResult){
		"handle":    func(v *processsvc.TerminalResult) { v.Observation.Handle += "2" },
		"exit":      func(v *processsvc.TerminalResult) { *v.Observation.ExitCode = 9 },
		"signal":    func(v *processsvc.TerminalResult) { v.Observation.ExitCode = nil; v.Observation.ExitSignal = 9 },
		"stdout":    func(v *processsvc.TerminalResult) { v.Observation.Stdout[0] ^= 1 },
		"stderr":    func(v *processsvc.TerminalResult) { v.Observation.Stderr[0] ^= 1 },
		"limit":     func(v *processsvc.TerminalResult) { v.Observation.OutputLimitReached = true },
		"cancel":    func(v *processsvc.TerminalResult) { v.Observation.CancelRequested = true },
		"timeout":   func(v *processsvc.TerminalResult) { v.Observation.TimedOut = true },
		"authority": func(v *processsvc.TerminalResult) { v.Observation.AuthorityLost = true },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			r, m, v, _, key := terminalFixture(t, []byte("out"), []byte("err"))
			publishTerminal(t, r, v)
			before := bytes.Clone(m.files[key])
			creates, replaces := m.creates, m.replaces
			change(&v)
			digest, err := r.PublishProcessTerminal(context.Background(), v)
			code(t, err, "WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
			if digest != "" || m.creates != creates || m.replaces != replaces || !bytes.Equal(before, m.files[key]) || r.fenced {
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
		if d != first || !domain.SHA256(d) {
			t.Fatal("concurrent digest mismatch")
		}
	}
	if m.creates != 3 || m.replaces != 1 {
		t.Fatal("concurrent duplicate wrote")
	}
}
func TestProcessTerminalReadOnlyAbsenceCorruptionAndCrossKind(t *testing.T) {
	r, m, v, id, key := terminalFixture(t, []byte("out"), []byte("err"))
	reserved := bytes.Clone(m.files[key])
	got, err := r.LoadProcessTerminal(context.Background(), id)
	if err != nil || got != nil || !bytes.Equal(reserved, m.files[key]) {
		t.Fatal("reserved became terminal")
	}
	delete(m.files, key)
	got, err = r.LoadProcessTerminal(context.Background(), id)
	if err != nil || got != nil {
		t.Fatal("missing result misclassified")
	}
	m.files[key] = reserved
	publishTerminal(t, r, v)
	_, e, _ := decodeProcessTerminal(m.files[key])
	chunkKey := processOutputKey(key, "stdout", e.Record.Stdout[0])
	stderrKey := processOutputKey(key, "stderr", e.Record.Stderr[0])
	baseline := make(map[string][]byte)
	for key, raw := range m.files {
		baseline[key] = bytes.Clone(raw)
	}
	for _, name := range []string{"missing-chunk", "malformed-chunk", "swapped-stream", "hash", "chunk-as-manifest", "malformed-manifest", "cross-kind", "swapped-operation", "read-error", "host-fence", "cancel"} {
		t.Run(name, func(t *testing.T) {
			files := make(map[string][]byte)
			for k, raw := range baseline {
				files[k] = bytes.Clone(raw)
			}
			store := &memory{files: files}
			reader := newRepository(store)
			want := "WORKSPACE_MUTATION_STATE_CORRUPT"
			ctx := context.Background()
			switch name {
			case "missing-chunk":
				delete(files, chunkKey)
			case "malformed-chunk":
				files[chunkKey] = []byte("bad")
			case "swapped-stream":
				files[chunkKey] = files[stderrKey]
			case "hash":
				files[chunkKey] = bytes.Replace(files[chunkKey], []byte(`"data":"b3V0"`), []byte(`"data":"YmFk"`), 1)
			case "chunk-as-manifest":
				files[key] = files[chunkKey]
			case "malformed-manifest":
				files[key] = []byte("bad")
			case "cross-kind":
				_, _, state := connectorV3Fixture(t)
				files[key], _ = encode(state)
			case "swapped-operation":
				other := v.Clone()
				other.Intent.OperationID = "other"
				files[key], _, _ = encodeProcessTerminal(other)
				want = "WORKSPACE_MUTATION_BINDING_MISMATCH"
			case "read-error":
				store.readErr = errors.New("read lost")
				want = "COMPUTER_MUTATION_STORE_UNAVAILABLE"
			case "host-fence":
				store.checkErr = errors.New("host fence")
				want = "COMPUTER_MUTATION_STORE_UNAVAILABLE"
			case "cancel":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
				want = "WORKSPACE_MUTATION_CANCELLED"
			}
			got, err := reader.LoadProcessTerminal(ctx, id)
			code(t, err, want)
			if got != nil || store.creates != 0 || store.replaces != 0 || reader.fenced {
				t.Fatal("load repaired or mutated")
			}
		})
	}
	// Ordinary mutation methods cannot reinterpret a process manifest.
	_, _, state := connectorV3Fixture(t)
	_, err = r.Load(context.Background(), id)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	_, err = r.Admit(context.Background(), state)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	err = r.Save(context.Background(), state)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	_, err = processAdapter(t, r, v.Scope).Reserve(context.Background(), v.Intent)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	if m.creates != 3 || m.replaces != 1 {
		t.Fatal("cross-kind methods wrote")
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

func (s *terminalFaultStore) create(key string, raw []byte) error {
	err := s.memory.create(key, raw)
	if err == nil && s.afterChunkCreate != nil {
		err = s.afterChunkCreate(key)
	}
	return err
}
func (s *terminalFaultStore) replace(key string, raw, previous []byte) error {
	err := s.memory.replace(key, raw, previous)
	if err == nil && s.afterRecordReplace != nil {
		err = s.afterRecordReplace(key)
	}
	return err
}
func (s *terminalFaultStore) read(key string) ([]byte, error) {
	raw, err := s.memory.read(key)
	if err == nil && s.afterRecordRead != nil {
		return s.afterRecordRead(key, raw)
	}
	return raw, err
}
func (s *terminalFaultStore) check() error {
	if s.beforeCheck != nil {
		if err := s.beforeCheck(); err != nil {
			return err
		}
	}
	return s.memory.check()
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
			digest, err := r.PublishProcessTerminal(ctx, v)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if digest != "" || !r.fenced {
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
			_, err = r.LoadProcessTerminal(context.Background(), id)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, err = processAdapter(t, r, v.Scope).Reserve(context.Background(), v.Intent)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, _, ordinary := fixture()
			_, err = r.Admit(context.Background(), ordinary)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			err = r.Save(context.Background(), ordinary)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			_, err = r.Load(context.Background(), ordinary.Binding().Identity)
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
			_, chunks, _ := encodeProcessTerminal(v)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if strings.HasPrefix(name, "orphan") {
				m.files[chunks[0].key] = bytes.Clone(chunks[0].raw)
				if name == "orphan-crossed" {
					m.files[chunks[0].key] = []byte("bad")
				}
			} else {
				publishTerminal(t, r, v)
				if name == "duplicate-missing-chunk" {
					delete(m.files, chunks[0].key)
				}
				if name == "duplicate-read-error" || name == "duplicate-cancel" {
					s := &terminalFaultStore{memory: m}
					r.disk = s
					s.afterRecordRead = func(k string, raw []byte) ([]byte, error) {
						if k == chunks[0].key {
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
			digest, err := r.PublishProcessTerminal(ctx, v)
			code(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			if digest != "" || !r.fenced || m.replaces != replaces || m.creates != creates+map[bool]int{true: 1, false: 0}[strings.HasPrefix(name, "orphan")] {
				t.Fatal("repair or duplicate write")
			}
			_, err = r.LoadProcessTerminal(context.Background(), id)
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
	var r *Repository
	_, err := r.PublishProcessTerminal(context.Background(), terminalValue(nil, nil))
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	_, err = r.LoadProcessTerminal(context.Background(), processIdentity(terminalValue(nil, nil).Scope, "op"))
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	r, m, _ := fixture()
	_, err = r.LoadProcessTerminal(context.Background(), domain.Identity{})
	code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
	if m.reads+m.creates+m.replaces+m.checks != 0 {
		t.Fatal("invalid read identity IO")
	}
}

// All result/codec evidence uses values and memory only, never native witnesses.
func terminalValue(stdout, stderr []byte) processsvc.TerminalResult {
	_, _, scope, intent := processFixture()
	code := 7
	return processsvc.TerminalResult{Scope: scope, Intent: intent, Observation: processsvc.Observation{
		Handle: "handle", Root: processsvc.RootExited, Waited: true, ExitCode: &code,
		GroupCleanup: processsvc.CleanupConfirmed, DescendantCleanup: processsvc.CleanupConfirmed, OutputDrained: true,
		Stdout: stdout, Stderr: stderr, StdoutNext: uint64(len(stdout)), StderrNext: uint64(len(stderr)),
		StdoutBytes: uint64(len(stdout)), StderrBytes: uint64(len(stderr)),
	}}
}
func terminalInvalidChanges() map[string]func(*processsvc.TerminalResult) {
	return map[string]func(*processsvc.TerminalResult){
		"running":             func(v *processsvc.TerminalResult) { v.Observation.Root = processsvc.RootRunning },
		"root-unknown":        func(v *processsvc.TerminalResult) { v.Observation.Root = "unknown" },
		"not-waited":          func(v *processsvc.TerminalResult) { v.Observation.Waited = false },
		"missing-exit":        func(v *processsvc.TerminalResult) { v.Observation.ExitCode = nil },
		"negative-exit":       func(v *processsvc.TerminalResult) { *v.Observation.ExitCode = -1 },
		"large-exit":          func(v *processsvc.TerminalResult) { *v.Observation.ExitCode = 256 },
		"exit-and-signal":     func(v *processsvc.TerminalResult) { v.Observation.ExitSignal = 9 },
		"negative-signal":     func(v *processsvc.TerminalResult) { v.Observation.ExitCode = nil; v.Observation.ExitSignal = -1 },
		"large-signal":        func(v *processsvc.TerminalResult) { v.Observation.ExitCode = nil; v.Observation.ExitSignal = 129 },
		"group-pending":       func(v *processsvc.TerminalResult) { v.Observation.GroupCleanup = processsvc.CleanupPending },
		"descendants-unknown": func(v *processsvc.TerminalResult) { v.Observation.DescendantCleanup = processsvc.CleanupUnverified },
		"undrained":           func(v *processsvc.TerminalResult) { v.Observation.OutputDrained = false },
		"empty-handle":        func(v *processsvc.TerminalResult) { v.Observation.Handle = "" },
		"invalid-handle":      func(v *processsvc.TerminalResult) { v.Observation.Handle = "handle/other" },
		"long-handle":         func(v *processsvc.TerminalResult) { v.Observation.Handle = strings.Repeat("h", 161) },
		"stdout-offset":       func(v *processsvc.TerminalResult) { v.Observation.StdoutOffset = 1 },
		"stderr-offset":       func(v *processsvc.TerminalResult) { v.Observation.StderrOffset = 1 },
		"stdout-next":         func(v *processsvc.TerminalResult) { v.Observation.StdoutNext++ },
		"stderr-next":         func(v *processsvc.TerminalResult) { v.Observation.StderrNext++ },
		"stdout-bytes":        func(v *processsvc.TerminalResult) { v.Observation.StdoutBytes++ },
		"stderr-bytes":        func(v *processsvc.TerminalResult) { v.Observation.StderrBytes++ },
		"overflow":            func(v *processsvc.TerminalResult) { v.Observation.StdoutBytes = ^uint64(0) },
		"window-only":         func(v *processsvc.TerminalResult) { v.Observation.Stdout = v.Observation.Stdout[:1] },
		"combined-oversize": func(v *processsvc.TerminalResult) {
			v.Observation.Stdout = make([]byte, processsvc.MaximumOutput)
			v.Observation.StdoutBytes, v.Observation.StdoutNext = processsvc.MaximumOutput, processsvc.MaximumOutput
		},
		"bad-scope":        func(v *processsvc.TerminalResult) { v.Scope.Host.LaunchDigest = "bad" },
		"scope-owner":      func(v *processsvc.TerminalResult) { v.Scope.OwnerID = "other" },
		"scope-host":       func(v *processsvc.TerminalResult) { v.Scope.Host.ConnectorGeneration = 0 },
		"scope-call":       func(v *processsvc.TerminalResult) { v.Scope.CallID = strings.Repeat("c", 121) },
		"scope-runtime":    func(v *processsvc.TerminalResult) { v.Scope.Host.RuntimeID = strings.Repeat("r", 121) },
		"intent-operation": func(v *processsvc.TerminalResult) { v.Intent.OperationID = "" },
		"intent-session":   func(v *processsvc.TerminalResult) { v.Intent.Binding.SessionID = strings.Repeat("s", 121) },
		"intent-seal":      func(v *processsvc.TerminalResult) { v.Intent.Seal.Digest = "bad" },
		"intent-workspace": func(v *processsvc.TerminalResult) { v.Intent.Seal.WorkspaceID = "" },
		"intent-root":      func(v *processsvc.TerminalResult) { v.Intent.Seal.Root = "/" },
		"intent-cwd":       func(v *processsvc.TerminalResult) { v.Intent.Seal.Cwd = "/other" },
		"intent-path":      func(v *processsvc.TerminalResult) { v.Intent.Seal.Cwd += "/.." },
		"intent-control":   func(v *processsvc.TerminalResult) { v.Intent.Seal.Cwd += "/\n" },
		"intent-device":    func(v *processsvc.TerminalResult) { v.Intent.Seal.RootIdentity.Device = "01" },
		"intent-inode":     func(v *processsvc.TerminalResult) { v.Intent.Seal.RootIdentity.Inode = "-1" },
		"intent-deadline":  func(v *processsvc.TerminalResult) { v.Intent.Deadline = time.Time{} },
	}
}
func TestProcessTerminalValueValidationAndClone(t *testing.T) {
	v := terminalValue([]byte{0, 255, 128}, []byte("err"))
	if !processsvc.ValidTerminalResult(v) {
		t.Fatal("valid value refused")
	}
	copy := v.Clone()
	copy.Observation.Stdout[0], copy.Observation.Stderr[0], *copy.Observation.ExitCode = 1, 1, 2
	if v.Observation.Stdout[0] != 0 || v.Observation.Stderr[0] != 'e' || *v.Observation.ExitCode != 7 {
		t.Fatal("clone aliases mutable fields")
	}
	v.Observation.ExitCode, v.Observation.ExitSignal = nil, 9
	if !processsvc.ValidTerminalResult(v) || v.Clone().Observation.ExitCode != nil {
		t.Fatal("signal result refused")
	}
	for name, change := range terminalInvalidChanges() {
		t.Run(name, func(t *testing.T) {
			bad := terminalValue([]byte("out"), []byte("err"))
			change(&bad)
			if processsvc.ValidTerminalResult(bad) {
				t.Fatal("invalid terminal value accepted")
			}
			_, _, err := encodeProcessTerminal(bad)
			code(t, err, "WORKSPACE_MUTATION_STATE_INVALID")
		})
	}
}
func TestProcessTerminalCodecCanonicalBoundsAndNamespaces(t *testing.T) {
	v := terminalValue(bytes.Repeat([]byte{0, 255, 128}, 24000), []byte("error"))
	v.Scope.Generation, v.Scope.ComputerGeneration, v.Scope.Host.ConnectorGeneration, v.Intent.Binding.TaskEpoch = ^uint64(0), ^uint64(0), ^uint64(0), ^uint64(0)
	v.Observation.OutputLimitReached, v.Observation.CancelRequested, v.Observation.TimedOut, v.Observation.AuthorityLost = true, true, true, true
	raw, chunks, err := encodeProcessTerminal(v)
	if err != nil {
		t.Fatal(err)
	}
	raw2, chunks2, err := encodeProcessTerminal(v.Clone())
	if err != nil || !bytes.Equal(raw, raw2) || len(chunks) != len(chunks2) {
		t.Fatal("nondeterministic encoding")
	}
	got, e, err := decodeProcessTerminal(raw)
	if err != nil || got.Scope != v.Scope || got.Intent.Binding != v.Intent.Binding || got.Intent.Seal != v.Intent.Seal || !got.Intent.Deadline.Equal(v.Intent.Deadline) {
		t.Fatal("lost original binding", err)
	}
	parent, _ := recordKey(processIdentity(v.Scope, v.Intent.OperationID))
	seen := map[string]bool{parent: true}
	index := 0
	for _, stream := range []struct {
		name string
		data []byte
		list []processOutputDigest
	}{{"stdout", v.Observation.Stdout, e.Record.Stdout}, {"stderr", v.Observation.Stderr, e.Record.Stderr}} {
		for _, d := range stream.list {
			c := chunks[index]
			if seen[c.key] || len(c.raw) > maxRecordBytes || c.key != processOutputKey(parent, stream.name, d) || !bytes.Equal(c.raw, chunks2[index].raw) {
				t.Fatal("namespace, bound or determinism failure")
			}
			seen[c.key] = true
			data, err := decodeProcessOutput(c.raw, parent, stream.name, d)
			if err != nil || !bytes.Equal(data, stream.data[d.Offset:d.Offset+uint64(d.Bytes)]) {
				t.Fatal("chunk decode", err)
			}
			data[0] ^= 1
			if bytes.Equal(data, stream.data[d.Offset:d.Offset+uint64(d.Bytes)]) {
				t.Fatal("returned data alias")
			}
			index++
		}
	}
	_, _, err = decodeProcess(raw)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	_, err = decode(raw)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
}
func TestProcessTerminalManifestStrictCorruption(t *testing.T) {
	v := terminalValue(bytes.Repeat([]byte("a"), 70000), []byte("err"))
	raw, chunks, _ := encodeProcessTerminal(v)
	_, base, _ := decodeProcessTerminal(raw)
	changes := map[string]func(*processTerminalEnvelope){
		"version":      func(e *processTerminalEnvelope) { e.Version = 4 },
		"kind":         func(e *processTerminalEnvelope) { e.Kind = "workspace_connector_mutation" },
		"reserved":     func(e *processTerminalEnvelope) { e.Record.Phase = "reserved" },
		"missing-list": func(e *processTerminalEnvelope) { e.Record.Stdout = nil },
		"gap":          func(e *processTerminalEnvelope) { e.Record.Stdout[1].Offset++ },
		"order": func(e *processTerminalEnvelope) {
			e.Record.Stdout[0], e.Record.Stdout[1] = e.Record.Stdout[1], e.Record.Stdout[0]
		},
		"duplicate":        func(e *processTerminalEnvelope) { e.Record.Stdout[1] = e.Record.Stdout[0] },
		"missing-chunk":    func(e *processTerminalEnvelope) { e.Record.Stdout = e.Record.Stdout[:2] },
		"extra-chunk":      func(e *processTerminalEnvelope) { e.Record.Stdout = append(e.Record.Stdout, e.Record.Stdout[0]) },
		"short-interior":   func(e *processTerminalEnvelope) { e.Record.Stdout[0].Bytes-- },
		"large-chunk":      func(e *processTerminalEnvelope) { e.Record.Stdout[0].Bytes++ },
		"zero-chunk":       func(e *processTerminalEnvelope) { e.Record.Stdout[0].Bytes = 0 },
		"invalid-hash":     func(e *processTerminalEnvelope) { e.Record.Stdout[0].SHA256 = strings.Repeat("A", 64) },
		"oversize":         func(e *processTerminalEnvelope) { e.Record.Observation.StdoutBytes = processsvc.MaximumOutput + 1 },
		"overflow":         func(e *processTerminalEnvelope) { e.Record.Observation.StdoutBytes = ^uint64(0) },
		"not-terminal":     func(e *processTerminalEnvelope) { e.Record.Observation.GroupCleanup = processsvc.CleanupUnverified },
		"wrong-next":       func(e *processTerminalEnvelope) { e.Record.Observation.StderrNext++ },
		"invalid-original": func(e *processTerminalEnvelope) { e.Record.Intent.Seal.Digest = "bad" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			_, e, _ := decodeProcessTerminal(raw)
			change(e)
			bad, _ := processCanonical(e)
			_, _, err := decodeProcessTerminal(bad)
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
	variants := map[string][]byte{
		"empty":               nil,
		"chunk-as-manifest":   chunks[0].raw,
		"trailing":            append(bytes.Clone(raw), '\n'),
		"extra-field":         bytes.Replace(raw, []byte(`"waited":true`), []byte(`"waited":true,"extra":false`), 1),
		"duplicate-field":     bytes.Replace(raw, []byte(`"waited":true`), []byte(`"waited":true,"waited":true`), 1),
		"missing-false":       bytes.Replace(raw, []byte(`,"timedOut":false`), nil, 1),
		"missing-zero":        bytes.Replace(raw, []byte(`"stdoutOffset":0,`), nil, 1),
		"noncanonical-number": bytes.Replace(raw, []byte(`"exitSignal":0`), []byte(`"exitSignal":-0`), 1),
		"oversize-record":     bytes.Repeat([]byte(" "), maxRecordBytes+1),
		"invalid-utf8":        {255},
	}
	reserved, _ := encodeProcess(v.Scope, v.Intent)
	variants["v4-reserved"] = reserved
	for name, bad := range variants {
		t.Run(name, func(t *testing.T) {
			_, _, err := decodeProcessTerminal(bad)
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
	if !validProcessDigests(base.Record.Stdout, uint64(len(v.Observation.Stdout))) {
		t.Fatal("original digest list lost")
	}
}
func TestProcessTerminalChunkStrictCorruption(t *testing.T) {
	v := terminalValue(bytes.Repeat([]byte("a"), processOutputChunkBytes), nil)
	raw, chunks, _ := encodeProcessTerminal(v)
	_, e, _ := decodeProcessTerminal(raw)
	d := e.Record.Stdout[0]
	parent, _ := recordKey(processIdentity(v.Scope, v.Intent.OperationID))
	changes := map[string]func(*processOutputEnvelope){
		"version": func(e *processOutputEnvelope) { e.Version = 4 },
		"kind":    func(e *processOutputEnvelope) { e.Kind = "workspace_connector_process_terminal" },
		"parent":  func(e *processOutputEnvelope) { e.Record.Parent = strings.Repeat("b", 64) + ".json" },
		"stream":  func(e *processOutputEnvelope) { e.Record.Stream = "stderr" },
		"offset":  func(e *processOutputEnvelope) { e.Record.Offset++ },
		"hash":    func(e *processOutputEnvelope) { e.Record.SHA256 = strings.Repeat("b", 64) },
		"payload": func(e *processOutputEnvelope) { e.Record.Data[0] ^= 1 },
		"short":   func(e *processOutputEnvelope) { e.Record.Data = e.Record.Data[:1] },
		"large":   func(e *processOutputEnvelope) { e.Record.Data = append(e.Record.Data, 'a') },
		"empty":   func(e *processOutputEnvelope) { e.Record.Data = nil },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			var c processOutputEnvelope
			if json.Unmarshal(chunks[0].raw, &c) != nil {
				t.Fatal("fixture")
			}
			change(&c)
			bad, _ := processCanonical(c)
			_, err := decodeProcessOutput(bad, parent, "stdout", d)
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
	for name, bad := range map[string][]byte{
		"missing": nil, "manifest": raw,
		"oversize-record":     bytes.Repeat([]byte("x"), maxRecordBytes+1),
		"extra":               bytes.Replace(chunks[0].raw, []byte(`"offset":0`), []byte(`"offset":0,"extra":0`), 1),
		"missing-offset":      bytes.Replace(chunks[0].raw, []byte(`"offset":0,`), nil, 1),
		"duplicate":           bytes.Replace(chunks[0].raw, []byte(`"offset":0`), []byte(`"offset":0,"offset":0`), 1),
		"base64-noncanonical": bytes.Replace(chunks[0].raw, []byte(`"data":"`), []byte("\"data\":\"\\n"), 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decodeProcessOutput(bad, parent, "stdout", d)
			code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
		})
	}
	for _, key := range []string{processOutputKey(parent, "stderr", d), processOutputKey(strings.Repeat("b", 64)+".json", "stdout", d), processOutputKey(parent, "stdout", processOutputDigest{Offset: 1, SHA256: d.SHA256}), processOutputKey(parent, "stdout", processOutputDigest{SHA256: strings.Repeat("b", 64)})} {
		if key == chunks[0].key || key == parent {
			t.Fatal("output key ignores binding")
		}
	}
}

// The stored bytes of the terminal manifest (v5 and v6), of one output chunk
// and the chunk's key.
func TestProcessTerminalStoredBytes(t *testing.T) {
	v := terminalValue([]byte("a<b>&\x00"), nil)
	v.Observation.CancelRequested, v.Observation.AuthorityLost = true, true
	raw, chunks, err := encodeProcessTerminal(v)
	if want := `{"schemaVersion":5,"kind":"workspace_connector_process_terminal","record":{"scope":{"host":{"profileId":"profile","backendGeneration":"backend","buildId":"build","runtimeId":"runtime","launchDigest":"` + strings.Repeat("b", 64) + `","connectorGeneration":"2"},"ownerId":"owner","computerId":"computer","callId":"call","computerGeneration":"7","generation":"4"},"intent":{"operationId":"op","binding":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"3","participantId":"participant","turnId":"turn"},"seal":{"digest":"` + strings.Repeat("a", 64) + `","workspaceId":"work","root":"/workspace/code","cwd":"/workspace/code/sub","device":"12","inode":"34","write":false},"deadlineUnixNano":"1900000000123456789"},"phase":"terminal","observation":{"handle":"handle","root":"exited","waited":true,"exitCode":7,"exitSignal":0,"groupCleanup":"confirmed","descendantCleanup":"confirmed","stdoutOffset":0,"stderrOffset":0,"stdoutNext":6,"stderrNext":0,"stdoutBytes":6,"stderrBytes":0,"outputLimitReached":false,"outputDrained":true,"cancelRequested":true,"timedOut":false,"authorityLost":true},"stdout":[{"offset":0,"bytes":6,"sha256":"36a40f76af34ec0249a3645c223a09d12e073722c161660551de6c28160a45aa"}],"stderr":[]}}` + "\n"; err != nil || string(raw) != want {
		t.Fatalf("v5 manifest drift: %s %v", raw, err)
	}
	if want := `{"schemaVersion":5,"kind":"workspace_connector_process_output","record":{"parent":"4a965d70c49dfb29c94deeaac6896b5f44ea438189fd585543b8642bfc03d88c.json","stream":"stdout","offset":0,"sha256":"36a40f76af34ec0249a3645c223a09d12e073722c161660551de6c28160a45aa","data":"YTxiPiYA"}}` + "\n"; len(chunks) != 1 || string(chunks[0].raw) != want || chunks[0].key != "7756dab5d6cc9a3a003831a34b6732830dc21e8c2ac2e6042d08d24000d2ff43.json" {
		t.Fatalf("output chunk drift: %+v", chunks)
	}
	v.Observation.Supervisor = processsvc.SupervisorExited
	v.Observation.GroupCleanup, v.Observation.DescendantCleanup = processsvc.CleanupUnverified, processsvc.CleanupUnverified
	v.Observation.ExitCode, v.Observation.ExitSignal = nil, 15
	raw, _, err = encodeProcessTerminal(v)
	if want := `{"schemaVersion":6,"kind":"workspace_connector_process_terminal","record":{"scope":{"host":{"profileId":"profile","backendGeneration":"backend","buildId":"build","runtimeId":"runtime","launchDigest":"` + strings.Repeat("b", 64) + `","connectorGeneration":"2"},"ownerId":"owner","computerId":"computer","callId":"call","computerGeneration":"7","generation":"4"},"intent":{"operationId":"op","binding":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"3","participantId":"participant","turnId":"turn"},"seal":{"digest":"` + strings.Repeat("a", 64) + `","workspaceId":"work","root":"/workspace/code","cwd":"/workspace/code/sub","device":"12","inode":"34","write":false},"deadlineUnixNano":"1900000000123456789"},"phase":"exited","observation":{"supervisorState":"exited","handle":"handle","root":"exited","waited":true,"exitCode":null,"exitSignal":15,"groupCleanup":"unverified","descendantCleanup":"unverified","stdoutOffset":0,"stderrOffset":0,"stdoutNext":6,"stderrNext":0,"stdoutBytes":6,"stderrBytes":0,"outputLimitReached":false,"outputDrained":true,"cancelRequested":true,"timedOut":false,"authorityLost":true},"stdout":[{"offset":0,"bytes":6,"sha256":"36a40f76af34ec0249a3645c223a09d12e073722c161660551de6c28160a45aa"}],"stderr":[]}}` + "\n"; err != nil || string(raw) != want {
		t.Fatalf("v6 manifest drift: %s %v", raw, err)
	}
}
