package history

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
)

// settledBytes is one record of a store held in memory.
type settledBytes struct {
	key string
	raw []byte
}

func qualifyFreshProcessHistory(entries []settledBytes, selection disk.SettledSelection) (bool, error) {
	return qualifyProcessHistoryBoundedContext(context.Background(), entries, selection, len(entries))
}

// qualifyProcessHistoryBoundedContext runs the one qualifier over records held
// in memory.
func qualifyProcessHistoryBoundedContext(ctx context.Context, entries []settledBytes, selection disk.SettledSelection, limit int) (bool, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, fault.Unavailable()
	}
	if len(entries) > limit {
		return false, preservedRefusal()
	}
	q, err := NewHistoryQualifier(ctx, selection)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if err := add(q, entry.key, entry.raw); err != nil {
			return false, err
		}
	}
	return q.Finish()
}

// add qualifies one record on its own. Checks that need another record wait
// for finish.
func add(q *HistoryQualifier, key string, raw []byte) error {
	return q.Read(key, raw)()
}

// processFixture is one connector process and its intent.
func processFixture() (process.ConnectorScope, process.Intent) {
	s := process.ConnectorScope{
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			LaunchDigest:        strings.Repeat("b", 64),
			ConnectorGeneration: 2,
		},
		OwnerID:            "owner",
		ComputerID:         "computer",
		CallID:             "call",
		ComputerGeneration: 7,
		Generation:         4,
	}
	i := process.Intent{
		OperationID: "op",
		Binding: authority.Binding{
			Identity: authority.Identity{
				OwnerID:   "owner",
				SessionID: "session",
				TaskID:    "task",
				TaskEpoch: 3,
			},
			ParticipantID: "participant",
			TurnID:        "turn",
		},
		Seal: process.Seal{
			Digest:      strings.Repeat("a", 64),
			WorkspaceID: "work",
			Root:        "/workspace/code",
			Cwd:         "/workspace/code/sub",
			RootIdentity: authority.RootIdentity{
				Device: "12",
				Inode:  "34",
			},
		},
		Deadline: time.Unix(1900000000, 123456789),
	}
	return s, i
}

// All result/codec evidence uses values and memory only, never native witnesses.
func terminalValue(stdout, stderr []byte) process.Completion {
	scope, intent := processFixture()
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

// retiredRecords are the five kinds as the removed self-test wrote them, taken
// from its encoders before they went, with the file edit one of its runs made.
func retiredRecords(t *testing.T) []settledBytes {
	t.Helper()
	golden, err := os.ReadFile(filepath.Join("..", "document", "testdata", "retired.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var out []settledBytes
	for _, line := range bytes.SplitAfter(golden, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		key, raw, found := bytes.Cut(line, []byte(" "))
		if !found {
			t.Fatal("golden line")
		}
		out = append(out, settledBytes{
			key: string(key),
			raw: raw,
		})
	}
	return out
}

func retiredSelection() disk.SettledSelection {
	return disk.SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
}

func recordsOfVersion(t *testing.T, records []settledBytes, version string) []settledBytes {
	t.Helper()
	var out []settledBytes
	for _, record := range records {
		if bytes.HasPrefix(record.raw, []byte(`{"schemaVersion":`+version+`,`)) {
			out = append(out, record)
		}
	}
	if len(out) == 0 {
		t.Fatal("no golden record of version", version)
	}
	return out
}

// settledRecords returns settled history in equal parts: read-only
// reservations, terminals with two output chunks, and completed file mutations.
func settledRecords(t *testing.T, records int) (disk.SettledSelection, []settledBytes) {
	t.Helper()
	scope, intent := processFixture()
	selection := disk.SettledSelection{
		OwnerID:    scope.OwnerID,
		ProfileID:  scope.Host.ProfileID,
		ComputerID: scope.ComputerID,
	}
	var entries []settledBytes
	add := func(key string, raw []byte) {
		entries = append(entries, settledBytes{
			key: key,
			raw: raw,
		})
	}
	keyed := func(id mutation.Identity) string {
		key, err := document.RecordKey(id)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	for n := 0; n < records; n++ {
		switch n % 3 {
		case 0:
			intent.OperationID = fmt.Sprintf("settled-reservation-%d", n)
			intent.Seal.Write = false
			raw, err := document.EncodeProcess(scope, intent)
			if err != nil {
				t.Fatal(err)
			}
			add(keyed(document.ProcessIdentity(scope, intent.OperationID)), raw)
		case 1:
			b := mutation.Binding{
				Identity: mutation.Identity{
					Scope:       mutation.ScopeOwnerSettings,
					OperationID: fmt.Sprintf("settled-write-%d", n),
					OwnerID:     scope.OwnerID,
					ProfileID:   scope.Host.ProfileID,
					ComputerID:  scope.ComputerID,
				},
				ComputerGeneration: 7,
				WorkspaceID:        "work",
				RelativePath:       "file.md",
				RequestDigest:      strings.Repeat("a", 64),
			}
			state, err := mutation.NewPrepared(b)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := document.Encode(state)
			if err != nil {
				t.Fatal(err)
			}
			add(keyed(b.Identity), raw)
		default:
			result := terminalValue([]byte(fmt.Sprintf("out-%d", n)), []byte("err"))
			result.Intent.OperationID = fmt.Sprintf("settled-terminal-%d", n)
			raw, chunks, err := document.EncodeProcessTerminal(result)
			if err != nil {
				t.Fatal(err)
			}
			add(keyed(document.ProcessIdentity(result.Scope, result.Intent.OperationID)), raw)
			for _, chunk := range chunks {
				add(chunk.Key, chunk.Raw)
			}
		}
	}
	return selection, entries
}

func TestFreshHistoryCancelledQualificationRefuses(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixtureForCancellation(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := qualifyProcessHistoryBoundedContext(ctx, entries, selection, len(entries)); err == nil {
		t.Fatal("cancelled qualification was accepted")
	}
}

func freshHistoryBoundaryFixtureForCancellation(t *testing.T) (disk.SettledSelection, []settledBytes) {
	t.Helper()
	scope, intent := processFixture()
	raw, err := document.EncodeProcess(scope, intent)
	if err != nil {
		t.Fatal(err)
	}
	key, err := document.RecordKey(document.ProcessIdentity(scope, intent.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	return disk.SettledSelection{
		OwnerID:    scope.OwnerID,
		ProfileID:  scope.Host.ProfileID,
		ComputerID: scope.ComputerID,
	}, []settledBytes{{
		key: key,
		raw: raw,
	}}
}

func TestFreshProcessHistorySeparatesReservationExitAndCleanup(t *testing.T) {
	selection := disk.SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	for _, kind := range []string{"read-reservation", "write-reservation", "clean-terminal", "group-only-terminal", "unconfirmed-terminal", "read-unconfirmed-terminal"} {
		t.Run(kind, func(t *testing.T) {
			value := terminalValue([]byte("retained output"), nil)
			value.Intent.Seal.Write = kind != "read-reservation" && kind != "read-unconfirmed-terminal"
			key, _ := document.RecordKey(document.ProcessIdentity(value.Scope, value.Intent.OperationID))
			var raw []byte
			var chunks []document.ProcessOutputPublication
			var err error
			if kind == "read-reservation" || kind == "write-reservation" {
				raw, err = document.EncodeProcess(value.Scope, value.Intent)
			} else {
				if kind == "group-only-terminal" {
					value.Observation.Supervisor = process.SupervisorExited
					value.Observation.DescendantCleanup = process.CleanupUnverified
				}
				if kind == "unconfirmed-terminal" || kind == "read-unconfirmed-terminal" {
					value.Observation.Supervisor = process.SupervisorExited
					value.Observation.GroupCleanup, value.Observation.DescendantCleanup = process.CleanupUnverified, process.CleanupUnverified
				}
				raw, chunks, err = document.EncodeProcessTerminal(value)
			}
			if err != nil {
				t.Fatal(err)
			}
			entries := []settledBytes{{key, bytes.Clone(raw)}}
			for _, chunk := range chunks {
				entries = append(entries, settledBytes{chunk.Key, bytes.Clone(chunk.Raw)})
			}
			unknown, err := qualifyFreshProcessHistory(entries, selection)
			wantUnknown := kind == "write-reservation" || kind == "unconfirmed-terminal"
			if err != nil || unknown != wantUnknown {
				t.Fatal("historical uncertainty blocked fresh work or was promoted to cleanup", unknown, err)
			}
			if !bytes.Equal(entries[0].raw, raw) {
				t.Fatal("retained operation was changed")
			}
			if len(chunks) > 0 {
				entries[1].raw[len(entries[1].raw)/2] ^= 1
				if _, err := qualifyFreshProcessHistory(entries, selection); err == nil {
					t.Fatal("corrupt output was hidden by a valid terminal")
				}
			}
			crossed := selection
			crossed.ComputerID = "other"
			if _, err := qualifyFreshProcessHistory(entries[:1], crossed); err == nil {
				t.Fatal("crossed old Computer identity admitted")
			}
		})
	}
}

func TestFreshProcessHistoryAdmitsAnUnnamedChunkOnlyBelowItsReservation(t *testing.T) {
	selection := disk.SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	value := terminalValue([]byte("retained output"), nil)
	key, err := document.RecordKey(document.ProcessIdentity(value.Scope, value.Intent.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := document.EncodeProcess(value.Scope, value.Intent)
	if err != nil {
		t.Fatal(err)
	}
	_, chunks, err := document.EncodeProcessTerminal(value)
	if err != nil || len(chunks) != 1 {
		t.Fatal(len(chunks), err)
	}
	// A terminal of the same process that names no output.
	terminal, _, err := document.EncodeProcessTerminal(terminalValue(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	chunk := settledBytes{chunks[0].Key, chunks[0].Raw}
	if _, err := qualifyFreshProcessHistory([]settledBytes{chunk, {key, reserved}}, selection); err != nil {
		t.Fatalf("a chunk below its reservation refused: %v", err)
	}
	other := strings.Repeat("a", 64) + ".json"
	for name, entries := range map[string][]settledBytes{
		"no parent":                {chunk},
		"a terminal not naming it": {{key, terminal}, chunk},
		"another key":              {{key, reserved}, {other, chunks[0].Raw}},
		"corrupt":                  {{key, reserved}, {chunks[0].Key, chunks[0].Raw[:len(chunks[0].Raw)-1]}},
	} {
		if _, err := qualifyFreshProcessHistory(entries, selection); err == nil {
			t.Fatalf("%s was admitted", name)
		}
	}
}

func TestFreshProcessHistoryRefusesUnsupportedOrExcessInventory(t *testing.T) {
	selection := disk.SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	for _, entries := range [][]settledBytes{
		make([]settledBytes, 2),
		{{
			key: "unknown",
			raw: []byte(`{"schemaVersion":99,"kind":"workspace_connector_process","record":{}}`),
		}},
	} {
		if _, err := qualifyFreshProcessHistory(entries, selection); err == nil {
			t.Fatal("unsupported history escaped complete inventory qualification", err)
		}
	}
}

// Settled history leaves the qualifier nothing to hold but its keys: what stays
// is what a later check asks for, the unfinished processes here.
func TestHistoryQualifierKeepsOnlyWhatALaterCheckAsksFor(t *testing.T) {
	selection, entries := settledRecords(t, 90)
	q, err := NewHistoryQualifier(context.Background(), selection)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := add(q, entry.key, entry.raw); err != nil {
			t.Fatal(err)
		}
	}
	held := len(q.claims) + len(q.chunks)
	if held != 0 || len(q.reservations) != 30 || len(q.seen) != len(entries) {
		t.Fatalf("held=%d reservations=%d seen=%d of %d", held, len(q.reservations), len(q.seen), len(entries))
	}
}

// Each kind alone passes over, whatever it needed beside it before: a cleanup
// without its creation, a settling marker without its run.
func TestRetiredRecordsNeedNoOtherRecord(t *testing.T) {
	for _, version := range []string{"7", "8", "9", "10", "11"} {
		for _, record := range recordsOfVersion(t, retiredRecords(t), version) {
			unknown, err := qualifyFreshProcessHistory([]settledBytes{record}, retiredSelection())
			if err != nil || unknown {
				t.Fatal(version, unknown, err)
			}
		}
	}
}
