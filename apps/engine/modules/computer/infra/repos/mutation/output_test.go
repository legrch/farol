package mutation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/pkg/ipc"
)

func TestProcessTerminalFullOutputRoundTripAndNoop(t *testing.T) {
	for _, test := range []struct {
		name   string
		stdout int
		stderr int
	}{
		{"empty", 0, 0}, {"one-byte", 1, 0}, {"chunk-boundary", process.OutputChunkBytes, 0},
		{"above-64-KiB", 70001, 39001}, {"four-MiB-stdout", process.MaximumOutput, 0},
		{"four-MiB-stderr", 0, process.MaximumOutput}, {"four-MiB-129-chunks", process.MaximumOutput - 1, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			size := test.stdout + test.stderr
			out := make([]byte, size)
			for n := range out {
				out[n] = byte(n)
			}
			r, m, v, id, key := terminalFixture(t, out[:test.stdout], out[test.stdout:])
			original := v.Clone()
			published := publishTerminal(t, r, v)
			if published != digest.Of(m.files[key]) {
				t.Fatal("digest is not exact manifest hash")
			}
			creates, replaces := m.creates, m.replaces
			for _, raw := range m.files {
				if len(raw) > document.MaxRecordBytes {
					t.Fatal("per-record limit widened")
				}
			}
			wantChunks := (len(v.Observation.Stdout)+process.OutputChunkBytes-1)/process.OutputChunkBytes + (len(v.Observation.Stderr)+process.OutputChunkBytes-1)/process.OutputChunkBytes
			if creates != wantChunks+1 || replaces != 1 {
				t.Fatal("unexpected publications", creates, replaces)
			}
			if publishTerminal(t, r, original) != published || m.creates != creates || m.replaces != replaces {
				t.Fatal("identical result wrote")
			}
			if len(v.Observation.Stdout) > 0 {
				v.Observation.Stdout[0] ^= 1
			}
			if len(v.Observation.Stderr) > 0 {
				v.Observation.Stderr[0] ^= 1
			}
			*v.Observation.ExitCode = 99
			got, err := r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
				Identity: id,
				Client:   identity.ChatGPT,
			})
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
			again, err := r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
				Identity: id,
				Client:   identity.ChatGPT,
			})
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
			got, err = newRepository(m).LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
				Identity: id,
				Client:   identity.ChatGPT,
			})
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
	got, err := r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
		Identity: id,
		Client:   identity.ChatGPT,
	})
	if err != nil {
		t.Fatal(err)
	}
	sameTerminal(t, &v, got)
	if m.creates != 3 || m.replaces != 1 {
		t.Fatal("unexpected signal publications")
	}
}

func TestProcessTerminalReadOnlyAbsenceCorruptionAndCrossKind(t *testing.T) {
	r, m, v, id, key := terminalFixture(t, []byte("out"), []byte("err"))
	reserved := bytes.Clone(m.files[key])
	got, err := r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
		Identity: id,
		Client:   identity.ChatGPT,
	})
	if err != nil || got != nil || !bytes.Equal(reserved, m.files[key]) {
		t.Fatal("reserved became terminal")
	}
	delete(m.files, key)
	got, err = r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
		Identity: id,
		Client:   identity.ChatGPT,
	})
	if err != nil || got != nil {
		t.Fatal("missing result misclassified")
	}
	m.files[key] = reserved
	publishTerminal(t, r, v)
	_, e, _ := document.DecodeProcessTerminal(m.files[key])
	chunkKey := document.ProcessOutputKey(key, "stdout", e.Record.Stdout[0])
	stderrKey := document.ProcessOutputKey(key, "stderr", e.Record.Stderr[0])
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
				files[key], _ = document.Encode(state)
			case "swapped-operation":
				other := v.Clone()
				other.Intent.OperationID = "other"
				files[key], _, _ = document.EncodeProcessTerminal(other)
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
			got, err := reader.LoadProcessTerminal(ctx, repoport.LoadProcessTerminalParams{
				Identity: id,
				Client:   identity.ChatGPT,
			})
			code(t, err, want)
			if got != nil || store.creates != 0 || store.replaces != 0 || reader.fenced {
				t.Fatal("load repaired or mutated")
			}
		})
	}
	// Ordinary mutation methods cannot reinterpret a process manifest.
	_, _, state := connectorV3Fixture(t)
	_, err = r.LoadMutation(context.Background(), id)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	admission, err := r.AdmitMutation(t.Context(), state)
	if err != nil || admission.Status != repoport.MutationHeld || admission.Record != nil {
		t.Fatal("the edit did not recognize the manifest", admission, err)
	}
	err = r.SaveMutation(context.Background(), state)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	_, err = processAdapter(t, r, v.Scope).ReserveProcess(context.Background(), v.Intent)
	code(t, err, "WORKSPACE_MUTATION_STATE_CORRUPT")
	if m.creates != 3 || m.replaces != 1 {
		t.Fatal("cross-kind methods wrote")
	}
}

func TestSupervisedResultUsesVersionSixAndPreservesUnverifiedCleanup(t *testing.T) {
	r, disk, value, id, key := terminalFixture(t, bytes.Repeat([]byte{0, 255, 'x'}, 25000), []byte("diagnostic"))
	value.Observation.Supervisor = process.SupervisorExited
	value.Observation.GroupCleanup, value.Observation.DescendantCleanup = process.CleanupUnverified, process.CleanupUnverified
	publishTerminal(t, r, value)
	got, err := r.LoadProcessTerminal(context.Background(), repoport.LoadProcessTerminalParams{
		Identity: id,
		Client:   identity.ChatGPT,
	})
	if err != nil {
		t.Fatal(err)
	}
	sameTerminal(t, &value, got)
	if got.State() != process.Exited {
		t.Fatal("known supervisor exit promoted to confirmed cleanup")
	}
	var envelope document.ProcessTerminalEnvelope
	if json.Unmarshal(disk.files[key], &envelope) != nil || envelope.Version != 6 || envelope.Record.Phase != "exited" {
		t.Fatal("new semantics used old record identity")
	}
	for _, change := range []func(*document.ProcessTerminalEnvelope){
		func(e *document.ProcessTerminalEnvelope) { e.Version = 5 },
		func(e *document.ProcessTerminalEnvelope) { e.Record.Phase = "terminal" },
		func(e *document.ProcessTerminalEnvelope) { e.Record.Observation.Supervisor = "" },
		func(e *document.ProcessTerminalEnvelope) { e.Record.Observation.Supervisor = process.SupervisorUnknown },
		func(e *document.ProcessTerminalEnvelope) { e.Record.Observation.Supervisor = process.SupervisorRunning },
	} {
		bad := envelope
		change(&bad)
		raw, err := processCanonical(bad)
		if err != nil {
			t.Fatal(err)
		}
		if value, _, err := document.DecodeProcessTerminal(raw); value != nil || err == nil {
			t.Fatal("cross-version or incomplete supervisor result accepted")
		}
	}
}

func TestForeignReadSkipsMissingOutput(t *testing.T) {
	r, m, value, id, key := terminalFixture(t, []byte("saved"), nil)
	publishTerminal(t, r, value)
	for name := range m.files {
		if name != key {
			delete(m.files, name)
		}
	}
	before := m.reads
	if result, err := r.LoadProcessTerminal(t.Context(), repoport.LoadProcessTerminalParams{
		Identity: id,
		Client:   identity.ClaudeLocal,
	}); err != nil || result != nil || m.reads != before+1 {
		t.Error("a foreign read reached the missing chunk", result, err, m.reads-before)
	}
	if result, err := r.LoadProcessTerminal(t.Context(), repoport.LoadProcessTerminalParams{
		Identity: id,
		Client:   identity.ChatGPT,
	}); err == nil || result != nil {
		t.Fatal("the owner lost the chunk failure", result, err)
	}
}

// processCanonical spells a value as the journal stores a record.
func processCanonical(value any) ([]byte, error) {
	raw, err := ipc.Stringify(value)
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}
