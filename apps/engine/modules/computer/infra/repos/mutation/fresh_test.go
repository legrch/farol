package mutation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// settledBytes is one record of a store held in memory.
type settledBytes struct {
	key string
	raw []byte
}

func qualifyFreshProcessHistory(entries []settledBytes, selection SettledSelection) (bool, error) {
	return qualifyProcessHistoryBoundedContext(context.Background(), entries, selection, len(entries))
}

// qualifyProcessHistoryBoundedContext runs the one qualifier over records held
// in memory.
func qualifyProcessHistoryBoundedContext(ctx context.Context, entries []settledBytes, selection SettledSelection, limit int) (bool, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, unavailable()
	}
	if len(entries) > limit {
		return false, preservedRefusal()
	}
	q, err := newHistoryQualifier(ctx, selection)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if err := q.add(entry.key, entry.raw); err != nil {
			return false, err
		}
	}
	return q.finish()
}

// add qualifies one record on its own. Checks that need another record wait
// for finish.
func (q *historyQualifier) add(key string, raw []byte) error {
	return q.read(key, raw)()
}

func TestFreshCancelledEmptyHistoryRefuses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	selection := SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	unknown, err := qualifyProcessHistoryBoundedContext(ctx, nil, selection, 0)
	if unknown || err == nil || err.Error() != "COMPUTER_MUTATION_STORE_UNAVAILABLE" {
		t.Fatalf("cancelled history accepted: %v %v", unknown, err)
	}
	err = legacyQualifyOutputs(ctx, nil, nil)
	if err == nil || err.Error() != "COMPUTER_MUTATION_STORE_UNAVAILABLE" {
		t.Fatalf("cancelled output validation accepted: %v", err)
	}
}

func TestFreshHistoryCancelledQualificationRefuses(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixtureForCancellation(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := qualifyProcessHistoryBoundedContext(ctx, entries, selection, len(entries)); err == nil {
		t.Fatal("cancelled qualification was accepted")
	}
}

func freshHistoryBoundaryFixtureForCancellation(t *testing.T) (SettledSelection, []settledBytes) {
	t.Helper()
	_, _, scope, intent := processFixture()
	raw, err := encodeProcess(scope, intent)
	if err != nil {
		t.Fatal(err)
	}
	key, err := recordKey(processIdentity(scope, intent.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	return SettledSelection{
		OwnerID:    scope.OwnerID,
		ProfileID:  scope.Host.ProfileID,
		ComputerID: scope.ComputerID,
	}, []settledBytes{{
		key: key,
		raw: raw,
	}}
}

func TestFreshProcessHistorySeparatesReservationExitAndCleanup(t *testing.T) {
	selection := SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	for _, kind := range []string{"read-reservation", "write-reservation", "clean-terminal", "group-only-terminal", "unconfirmed-terminal", "read-unconfirmed-terminal"} {
		t.Run(kind, func(t *testing.T) {
			value := terminalValue([]byte("retained output"), nil)
			value.Intent.Seal.Write = kind != "read-reservation" && kind != "read-unconfirmed-terminal"
			key, _ := recordKey(processIdentity(value.Scope, value.Intent.OperationID))
			var raw []byte
			var chunks []processOutputPublication
			var err error
			if kind == "read-reservation" || kind == "write-reservation" {
				raw, err = encodeProcess(value.Scope, value.Intent)
			} else {
				if kind == "group-only-terminal" {
					value.Observation.Supervisor = process.SupervisorExited
					value.Observation.DescendantCleanup = process.CleanupUnverified
				}
				if kind == "unconfirmed-terminal" || kind == "read-unconfirmed-terminal" {
					value.Observation.Supervisor = process.SupervisorExited
					value.Observation.GroupCleanup, value.Observation.DescendantCleanup = process.CleanupUnverified, process.CleanupUnverified
				}
				raw, chunks, err = encodeProcessTerminal(value)
			}
			if err != nil {
				t.Fatal(err)
			}
			entries := []settledBytes{{key, bytes.Clone(raw)}}
			for _, chunk := range chunks {
				entries = append(entries, settledBytes{chunk.key, bytes.Clone(chunk.raw)})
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
	selection := SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	value := terminalValue([]byte("retained output"), nil)
	key, err := recordKey(processIdentity(value.Scope, value.Intent.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := encodeProcess(value.Scope, value.Intent)
	if err != nil {
		t.Fatal(err)
	}
	_, chunks, err := encodeProcessTerminal(value)
	if err != nil || len(chunks) != 1 {
		t.Fatal(len(chunks), err)
	}
	// A terminal of the same process that names no output.
	terminal, _, err := encodeProcessTerminal(terminalValue(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	chunk := settledBytes{chunks[0].key, chunks[0].raw}
	if _, err := qualifyFreshProcessHistory([]settledBytes{chunk, {key, reserved}}, selection); err != nil {
		t.Fatalf("a chunk below its reservation refused: %v", err)
	}
	other := strings.Repeat("a", 64) + ".json"
	for name, entries := range map[string][]settledBytes{
		"no parent":                {chunk},
		"a terminal not naming it": {{key, terminal}, chunk},
		"another key":              {{key, reserved}, {other, chunks[0].raw}},
		"corrupt":                  {{key, reserved}, {chunks[0].key, chunks[0].raw[:len(chunks[0].raw)-1]}},
	} {
		if _, err := qualifyFreshProcessHistory(entries, selection); err == nil {
			t.Fatalf("%s was admitted", name)
		}
	}
}

func TestFreshProcessHistoryRefusesUnsupportedOrExcessInventory(t *testing.T) {
	selection := SettledSelection{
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

// legacyQualifyFreshProcessHistory is the qualifier exactly as it stood before
// streaming: it holds every record's bytes and qualifies them in one pass. It is
// the frozen oracle that the streaming qualifier must agree with, verdict for
// verdict and error for error, on every corpus the tests below build.
func legacyQualifyFreshProcessHistory(ctx context.Context, entries []settledBytes, selection SettledSelection, limit int) (bool, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, unavailable()
	}
	if len(entries) > limit || !mutation.Identifier(selection.OwnerID, 160) || !mutation.Identifier(selection.ProfileID, 160) || !mutation.Identifier(selection.ComputerID, 160) {
		return false, preservedRefusal()
	}
	unknownWrite := false
	parents := map[string]mutation.Identity{}
	seen := map[string]bool{}
	expected := make([]legacyExpectedRecord, len(entries))
	for n, entry := range entries {
		if ctx.Err() != nil {
			return false, unavailable()
		}
		if seen[entry.key] {
			return false, preservedRefusal()
		}
		seen[entry.key] = true
		var header struct {
			Version uint8           `json:"schemaVersion"`
			Kind    string          `json:"kind"`
			Record  json.RawMessage `json:"record"`
		}
		if decodeStrict(entry.raw, &header) != nil {
			return false, preservedRefusal()
		}
		expected[n] = legacyExpectedRecord{Key: entry.key}
		var identity mutation.Identity
		var retiredKey string
		switch {
		case header.Version == 2 && header.Kind == "workspace_owner_mutation", header.Version == 3 && header.Kind == "workspace_connector_mutation":
			state, err := decode(entry.raw)
			if err != nil {
				return false, preservedRefusal()
			}
			identity = state.Binding().Identity
		case retired(header.Version, header.Kind):
			var err error
			identity, retiredKey, _, err = decodeRetired(entry.raw)
			if err != nil {
				return false, preservedRefusal()
			}
		case header.Version == 4 && header.Kind == "workspace_connector_process":
			scope, intent, err := decodeProcess(entry.raw)
			if err != nil {
				return false, preservedRefusal()
			}
			identity = processIdentity(scope, intent.OperationID)
			if intent.Seal.Write {
				unknownWrite = true
			}
		case (header.Version == 5 || header.Version == 6) && header.Kind == "workspace_connector_process_terminal":
			result, _, err := decodeProcessTerminal(entry.raw)
			if err != nil || result == nil {
				return false, preservedRefusal()
			}
			identity = processIdentity(result.Scope, result.Intent.OperationID)
			parents[entry.key] = identity
			if result.Intent.Seal.Write && !processTerminalGroupConfirmed(result) {
				unknownWrite = true
			}
		case header.Version == 5 && header.Kind == "workspace_connector_process_output":
			// The existing terminal/output validator below binds every chunk to
			// its complete parent result, digest and original identity.
			continue
		default:
			return false, preservedRefusal()
		}
		key, err := recordKey(identity)
		if retiredKey != "" {
			key = retiredKey
		}
		if err != nil || key != entry.key || identity.OwnerID != selection.OwnerID || identity.ProfileID != selection.ProfileID || identity.ComputerID != selection.ComputerID {
			return false, preservedRefusal()
		}
		expected[n].Identity = identity
	}
	for n, entry := range entries {
		if ctx.Err() != nil {
			return false, unavailable()
		}
		if expected[n].Identity.OwnerID != "" {
			continue
		}
		var envelope processOutputEnvelope
		if decodeStrict(entry.raw, &envelope) != nil {
			return false, preservedRefusal()
		}
		identity, ok := parents[envelope.Record.Parent]
		if !ok {
			return false, preservedRefusal()
		}
		expected[n].Identity, expected[n].OutputParent = identity, envelope.Record.Parent
	}
	if err := legacyQualifyOutputs(ctx, entries, expected); err != nil {
		if ctx.Err() != nil {
			return false, unavailable()
		}
		return false, preservedRefusal()
	}
	if ctx.Err() != nil {
		return false, unavailable()
	}
	if unknownWrite {
		return true, nil
	}
	return false, nil
}

// A nil repository cannot be inspected, so only a start that must not inspect
// succeeds over it.
func TestFreshHistoryInspectsOnlyForAFreshStart(t *testing.T) {
	selection := SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	var absent *Repo
	if unknown, err := absent.FreshHistory(context.Background(), false, selection); unknown || err != nil {
		t.Fatal("a start that is not fresh inspected history", unknown, err)
	}
	unknown, err := absent.FreshHistory(context.Background(), true, selection)
	var failure *Failure
	if unknown || !errors.As(err, &failure) || !strings.HasPrefix(err.Error(), "FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\n") {
		t.Fatal("unreadable history did not refuse the fresh start", unknown, err)
	}
}

// legacyExpectedRecord is the input of the independent startup oracle.
type legacyExpectedRecord struct {
	Key string
	// OutputParent binds a chunk to an independently selected process result.
	OutputParent string `json:",omitempty"`
	Identity     mutation.Identity
}

func legacyQualifyOutputs(ctx context.Context, entries []settledBytes, expected []legacyExpectedRecord) error {
	if ctx == nil || ctx.Err() != nil {
		return unavailable()
	}
	named := make(map[string]string)
	selected := make(map[string]legacyExpectedRecord, len(expected))
	byKey := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			return unavailable()
		}
		if _, exists := byKey[entry.key]; exists {
			return preservedRefusal()
		}
		byKey[entry.key] = entry.raw
	}
	for _, e := range expected {
		if ctx.Err() != nil {
			return unavailable()
		}
		selected[e.Key] = e
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return unavailable()
		}
		var header struct {
			Version uint8           `json:"schemaVersion"`
			Kind    string          `json:"kind"`
			Record  json.RawMessage `json:"record"`
		}
		if decodeStrict(entry.raw, &header) != nil {
			return preservedRefusal()
		}
		if (header.Version != 6 && header.Version != 5) || header.Kind != "workspace_connector_process_terminal" {
			continue
		}
		_, terminal, err := decodeProcessTerminal(entry.raw)
		if err != nil {
			return preservedRefusal()
		}
		for _, stream := range []struct {
			name   string
			chunks []processOutputDigest
		}{{"stdout", terminal.Record.Stdout}, {"stderr", terminal.Record.Stderr}} {
			for _, chunk := range stream.chunks {
				if ctx.Err() != nil {
					return unavailable()
				}
				key := processOutputKey(entry.key, stream.name, chunk)
				e, ok := selected[key]
				if !ok || e.OutputParent != entry.key || e.Identity != selected[entry.key].Identity || named[key] != "" {
					return preservedRefusal()
				}
				named[key] = entry.key
				if _, err := decodeProcessOutput(byKey[key], entry.key, stream.name, chunk); err != nil {
					return preservedRefusal()
				}
			}
		}
	}
	for _, e := range expected {
		if ctx.Err() != nil {
			return unavailable()
		}
		if e.OutputParent != "" && named[e.Key] != e.OutputParent {
			return preservedRefusal()
		}
	}
	return nil
}
